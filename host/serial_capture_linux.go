//go:build linux

package main

import (
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "strconv"
 "strings"
 "sync"
 "syscall"
 "time"
 "unsafe"
 "unicode/utf8"
 "encoding/base64"
)

// One explicit, bounded, receive-only session per builder. No shell, input,
// firmware writes, or intentional reset. Opening USB serial can still reset
// some devices. Reconnect only to the same USB serial at the original path.
const serialBufferLimit=256*1024
type serialCapture struct {
 mu sync.Mutex
 id,port,identity,baud string
 started,deadline,ended time.Time
 connected bool
 received,dropped int64
 reconnects int
 log []byte
 stop chan struct{}
 done chan struct{}
 once sync.Once
}
var serialCaptureState struct{sync.Mutex; session *serialCapture}

func serialBaud(value string)(uint32,error){
 switch value{case "9600":return syscall.B9600,nil;case "57600":return syscall.B57600,nil;case "115200":return syscall.B115200,nil;case "230400":return syscall.B230400,nil;case "460800":return syscall.B460800,nil;case "921600":return syscall.B921600,nil}
 return 0,errors.New("unsupported serial baud")
}
func serialUSBIdentity(port string)(string,error){
 if !esp32PortName.MatchString(port){return "",errors.New("invalid USB serial port")}
 path,err:=filepath.EvalSymlinks(filepath.Join("/sys/class/tty",filepath.Base(port),"device"));if err!=nil{return "",err}
 for p:=path;strings.HasPrefix(p,"/sys/devices/");p=filepath.Dir(p){
  vendor,e:=os.ReadFile(filepath.Join(p,"idVendor"));if e!=nil{continue}
  product,e:=os.ReadFile(filepath.Join(p,"idProduct"));if e!=nil{continue}
  serial,e:=os.ReadFile(filepath.Join(p,"serial"));if e!=nil||strings.TrimSpace(string(serial))==""{return "",errors.New("USB serial identity unavailable; cannot safely reconnect")}
  return p+"|"+strings.TrimSpace(string(vendor))+"|"+strings.TrimSpace(string(product))+"|"+strings.TrimSpace(string(serial)),nil
 }
 return "",errors.New("USB serial device identity unavailable")
}
func openSerialReceive(port,identity string,baud uint32)(int,error){return openSerialMode(port,identity,baud,syscall.O_RDONLY)}
func openSerialMode(port,identity string,baud uint32,access int)(int,error){
 if err:=validateESP32Port(port);err!=nil{return -1,err}
 before,err:=serialUSBIdentity(port);if err!=nil||before!=identity{return -1,errors.New("USB serial identity changed")}
 fd,err:=syscall.Open(port,access|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_NOFOLLOW,0);if err!=nil{return -1,err}
 var stat syscall.Stat_t
 if err=syscall.Fstat(fd,&stat);err!=nil||stat.Mode&syscall.S_IFMT!=syscall.S_IFCHR{syscall.Close(fd);return -1,errors.New("serial handle not a character device")}
 var term syscall.Termios
 _,_,errno:=syscall.Syscall(syscall.SYS_IOCTL,uintptr(fd),uintptr(syscall.TCGETS),uintptr(unsafe.Pointer(&term)))
 if errno!=0{syscall.Close(fd);return -1,errno}
 term.Iflag=0;term.Oflag=0;term.Lflag=0
 term.Cflag=baud|syscall.CS8|syscall.CREAD|syscall.CLOCAL
 term.Ispeed=baud;term.Ospeed=baud
 term.Cc[syscall.VMIN]=0;term.Cc[syscall.VTIME]=0
 _,_,errno=syscall.Syscall(syscall.SYS_IOCTL,uintptr(fd),uintptr(syscall.TCSETS),uintptr(unsafe.Pointer(&term)))
 if errno!=0{syscall.Close(fd);return -1,errno}
 after,err:=serialUSBIdentity(port);if err!=nil||after!=identity{syscall.Close(fd);return -1,errors.New("USB serial identity changed during open")}
 return fd,nil
}
func (s *serialCapture) appendLocked(data []byte,now time.Time,deviceData bool){
 if deviceData{s.received+=int64(len(data))}
 entry:=append([]byte("["+now.UTC().Format(time.RFC3339Nano)+"] "),data...)
 if len(entry)==0||entry[len(entry)-1]!='\n'{entry=append(entry,'\n')}
 if len(entry)>=serialBufferLimit{s.dropped+=int64(len(s.log)+len(entry)-serialBufferLimit);s.log=append(s.log[:0],entry[len(entry)-serialBufferLimit:]...);return}
 if excess:=len(s.log)+len(entry)-serialBufferLimit;excess>0{s.dropped+=int64(excess);copy(s.log,s.log[excess:]);s.log=s.log[:len(s.log)-excess]}
 s.log=append(s.log,entry...)
}
func (s *serialCapture) event(message string){
 s.mu.Lock();defer s.mu.Unlock();s.appendLocked([]byte("[capture] "+message),time.Now(),false)
}
func (s *serialCapture) run(fd int,baud uint32){
 defer func(){if fd>=0{syscall.Close(fd)};s.mu.Lock();s.connected=false;s.ended=time.Now();s.appendLocked([]byte("[capture] session ended"),s.ended,false);s.mu.Unlock();close(s.done)}()
 s.event("receive-only serial opened")
 buf:=make([]byte,4096);nextCheck:=time.Now().Add(time.Second);nextRetry:=time.Time{}
 for time.Now().Before(s.deadline){
  select{case <-s.stop:return;default:}
  now:=time.Now()
  if fd>=0&&now.After(nextCheck){
   nextCheck=now.Add(time.Second)
   if identity,err:=serialUSBIdentity(s.port);err!=nil||identity!=s.identity{syscall.Close(fd);fd=-1;s.mu.Lock();s.connected=false;s.mu.Unlock();s.event("USB disconnected or identity changed")}
  }
  if fd<0{
   if now.After(nextRetry){nextRetry=now.Add(time.Second);if opened,err:=openSerialReceive(s.port,s.identity,baud);err==nil{fd=opened;s.mu.Lock();s.connected=true;s.reconnects++;s.mu.Unlock();s.event("same USB device reconnected");nextCheck=now.Add(time.Second)}}
  }else{
   n,err:=syscall.Read(fd,buf)
   if n>0{s.mu.Lock();s.appendLocked(buf[:n],time.Now(),true);s.mu.Unlock()}
   if err!=nil&&err!=syscall.EAGAIN&&err!=syscall.EWOULDBLOCK&&err!=syscall.EINTR{syscall.Close(fd);fd=-1;s.mu.Lock();s.connected=false;s.mu.Unlock();s.event("serial read interrupted; attempting same-device reconnect")}
   if n>0{continue}
  }
  select{case <-s.stop:return;case <-time.After(20*time.Millisecond):}
 }
}
func serialCaptureBusy(port string)bool{
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 s:=serialCaptureState.session;if s==nil||s.port!=port{return false}
 select{case <-s.done:return false;default:return true}
}
func startSerialCapture(jobID,port,baudValue,durationValue string)(string,error){
 if !smokeJobPattern.MatchString(jobID){return "",errors.New("invalid capture identity")}
 baud,err:=serialBaud(baudValue);if err!=nil{return "",err}
 seconds,err:=strconv.Atoi(durationValue);if err!=nil||seconds<10||seconds>1800{return "",errors.New("capture duration must be 10–1800 seconds")}
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 if old:=serialCaptureState.session;old!=nil{select{case <-old.done:default:return "",errors.New("serial capture already active; stop it before starting another")}}
 identity,err:=serialUSBIdentity(port);if err!=nil{return "",err}
 fd,err:=openSerialReceive(port,identity,baud);if err!=nil{return "",err}
 now:=time.Now();s:=&serialCapture{id:jobID,port:port,identity:identity,baud:baudValue,started:now,deadline:now.Add(time.Duration(seconds)*time.Second),connected:true,log:make([]byte,0,serialBufferLimit),stop:make(chan struct{}),done:make(chan struct{})}
 serialCaptureState.session=s;go s.run(fd,baud)
 return fmt.Sprintf("Serial capture %s armed on %s at %s baud for %d seconds (receive-only; rolling 256 KiB)",jobID,port,baudValue,seconds),nil
}
func getSerialCapture(id string)(*serialCapture,error){
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 s:=serialCaptureState.session;if s==nil||s.id!=id{return nil,errors.New("serial capture not found on this builder")};return s,nil
}
func readSerialCapture(c config,jobID,id string)(string,error){
 s,err:=getSerialCapture(id);if err!=nil{return "",err}
 s.mu.Lock()
 raw:=append([]byte(nil),s.log...)
 report:=map[string]any{"capture_id":s.id,"port":s.port,"baud":s.baud,"started_at":s.started,"deadline":s.deadline,"ended_at":s.ended,"active":s.ended.IsZero(),"connected":s.connected,"device_bytes_received":s.received,"rolling_bytes_discarded":s.dropped,"reconnects":s.reconnects,"log":strings.ToValidUTF8(string(raw),"\uFFFD")}
 received:=s.received;s.mu.Unlock()
 if !utf8.Valid(raw){report["raw_log_base64"]=base64.StdEncoding.EncodeToString(raw)}
 payload,err:=json.MarshalIndent(report,"","  ");if err!=nil{return "",err}
 if err=uploadFabricAsset(c,jobID,"serial-capture.json","application/json",payload);err!=nil{return "",err}
 return fmt.Sprintf("Serial capture %s: %d device bytes received; %d retained log bytes",id,received,len(raw)),nil
}
func stopSerialCapture(id string)(string,error){
 s,err:=getSerialCapture(id);if err!=nil{return "",err}
 s.once.Do(func(){close(s.stop)})
 select{case <-s.done:return "Serial capture stopped; retained buffer available",nil;case <-time.After(2*time.Second):return "",errors.New("serial capture stop timed out")}
}
