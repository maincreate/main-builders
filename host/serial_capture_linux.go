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

// Explicitly enabled per-attachment sessions. Rolling mode is indefinite,
// with age and byte ceilings; never attach to an unknown USB identity.
const serialBufferLimit=256*1024
const serialRollingDefault=1024*1024
const serialRollingMax=1024*1024
const serialRollingRetention=time.Hour
const serialMaxSessions=8
type serialEntry struct{at time.Time;size int}
type serialCapture struct {
 mu sync.Mutex
 ioMu sync.Mutex
 fd int
 rolling bool
 byteLimit int
 entries []serialEntry
 expired int64
 id,port,identity,baud string
 started,deadline,ended time.Time
 connected bool
 received,dropped int64
 reconnects int
 lastReconnectMS int64
 lastTTYAddToOpenMS *int64
 lastReconnectTrigger string
 log []byte
 stop chan struct{}
 done chan struct{}
 once sync.Once
}
var serialCaptureState struct{sync.Mutex; sessions map[string]*serialCapture}

func serialBaud(value string)(uint32,error){
 rate,err:=strconv.ParseUint(value,10,32)
 if err!=nil||rate<50||rate>12000000||strconv.FormatUint(rate,10)!=value{return 0,errors.New("serial baud must be a decimal integer from 50 to 12000000")}
 return uint32(rate),nil
}
// Linux asm-generic termios2 ABI (amd64 and arm64). Unlike TCSETS, BOTHER
// permits explicit numeric speeds outside the legacy baud constant table.
type serialTermios2 struct{
 Iflag,Oflag,Cflag,Lflag uint32
 Line uint8
 Cc [19]uint8
 Ispeed,Ospeed uint32
}
const serialTCGETS2=0x802c542a
const serialTCSETS2=0x402c542b
const serialBOTHER=0x1000
func configureSerialBaud(fd int,baud uint32)error{
 var term serialTermios2
 _,_,errno:=syscall.Syscall(syscall.SYS_IOCTL,uintptr(fd),serialTCGETS2,uintptr(unsafe.Pointer(&term)))
 if errno!=0{return fmt.Errorf("read serial settings: %w",errno)}
 term.Iflag=0;term.Oflag=0;term.Lflag=0
 term.Cflag=serialBOTHER|syscall.CS8|syscall.CREAD|syscall.CLOCAL
 term.Ispeed=baud;term.Ospeed=baud
 term.Cc[syscall.VMIN]=0;term.Cc[syscall.VTIME]=0
 _,_,errno=syscall.Syscall(syscall.SYS_IOCTL,uintptr(fd),serialTCSETS2,uintptr(unsafe.Pointer(&term)))
 if errno!=0{return fmt.Errorf("set serial baud %d: %w",baud,errno)}
 _,_,errno=syscall.Syscall(syscall.SYS_IOCTL,uintptr(fd),serialTCGETS2,uintptr(unsafe.Pointer(&term)))
 if errno!=0{return fmt.Errorf("verify serial baud: %w",errno)}
 // Drivers may round to a realizable divisor. Reject a material mismatch,
 // but do not mistake kernel readback for physical wire-rate verification.
 for _,actual:=range []uint32{term.Ispeed,term.Ospeed}{
  if uint64(actual)*100<uint64(baud)*98||uint64(actual)*100>uint64(baud)*102{return fmt.Errorf("serial driver returned %d baud for requested %d",actual,baud)}
 }
 return nil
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
 if err=configureSerialBaud(fd,baud);err!=nil{syscall.Close(fd);return -1,err}
 after,err:=serialUSBIdentity(port);if err!=nil||after!=identity{syscall.Close(fd);return -1,errors.New("USB serial identity changed during open")}
 return fd,nil
}
func (s *serialCapture) dropFirstLocked(expired bool){
 if len(s.entries)==0{return}
 n:=s.entries[0].size
 if expired{s.expired+=int64(n)}else{s.dropped+=int64(n)}
 s.log=s.log[n:];s.entries=s.entries[1:]
 if len(s.log)==0{s.log=nil;s.entries=nil}
}
func (s *serialCapture) pruneLocked(now time.Time){
 for len(s.entries)>0&&!s.entries[0].at.After(now.Add(-serialRollingRetention)){s.dropFirstLocked(true)}
}
func (s *serialCapture) limit()int{if s.byteLimit>0{return s.byteLimit};return serialBufferLimit}
func rollingSerialLimit(value string)(int,error){
 switch value{case "":return serialRollingDefault,nil;case "64":return 64*1024,nil;case "256":return 256*1024,nil;case "512":return 512*1024,nil;case "1024":return serialRollingMax,nil}
 return 0,errors.New("serial buffer limit must be 64, 256, 512 or 1024 KiB")
}
func (s *serialCapture) appendLocked(data []byte,now time.Time,deviceData bool){
 diagnosticObserveSerial(s.id,now,data,deviceData)
 if deviceData{s.received+=int64(len(data))}
 s.pruneLocked(now)
 entry:=append([]byte("["+now.UTC().Format(time.RFC3339Nano)+"] "),data...)
 if len(entry)==0||entry[len(entry)-1]!='\n'{entry=append(entry,'\n')}
 limit:=s.limit()
 if len(entry)>limit{s.dropped+=int64(len(entry)-limit);entry=entry[len(entry)-limit:]}
 for len(s.log)+len(entry)>limit&&len(s.entries)>0{s.dropFirstLocked(false)}
 s.log=append(s.log,entry...);s.entries=append(s.entries,serialEntry{now,len(entry)})
}
func (s *serialCapture) event(message string){
 s.mu.Lock();defer s.mu.Unlock();s.appendLocked([]byte("[capture] "+message),time.Now(),false)
}
func (s *serialCapture) closeLocked(){
 if s.fd>=0{syscall.Close(s.fd);s.fd=-1}
 s.mu.Lock();s.connected=false;s.mu.Unlock()
}
func (s *serialCapture) run(baud uint32){
 defer func(){s.ioMu.Lock();s.closeLocked();s.ioMu.Unlock();s.mu.Lock();s.ended=time.Now();s.appendLocked([]byte("[capture] session ended"),s.ended,false);s.mu.Unlock();close(s.done)}()
 s.event("serial session started; original identity required for attachment")
 monitor,monitorErr:=openSerialUevents()
 if monitorErr!=nil{s.event("kernel tty event monitor unavailable; using fast polling: "+monitorErr.Error())}else{defer syscall.Close(monitor);s.event("kernel tty event monitor active")}
 eventBuf:=make([]byte,8192)
 buf:=make([]byte,4096);nextCheck:=time.Now().Add(time.Second);nextRetry:=time.Time{}
 disconnectedAt:=time.Time{};fastSince:=time.Now();ttyAddedAt:=time.Time{};ttyAddedPort:=""
 access:=syscall.O_RDONLY;if s.rolling{access=syscall.O_RDWR}
 for s.rolling||time.Now().Before(s.deadline){
  select{case <-s.stop:return;default:}
  readData:=false
  // A gesture or exclusive tool owns the descriptor while this lock is held.
  s.ioMu.Lock()
  now:=time.Now()
  markDisconnected:=func(why string){
   s.closeLocked();disconnectedAt=now;fastSince=now;nextRetry=time.Time{};ttyAddedAt=time.Time{};ttyAddedPort=""
   s.event(why)
  }
  // A remove affects only the current tty; any add can wake a disconnected
  // capture, but the unique enrolled USB identity still authorizes attachment.
  drainSerialUevents(monitor,eventBuf,func(ev serialTTYEvent){
   if ev.action=="remove"{
    if s.fd>=0&&ev.port==s.port{markDisconnected("USB tty removed; reconnect pending")}
    if ev.port==ttyAddedPort{ttyAddedAt=time.Time{};ttyAddedPort=""}
   }else if ev.action=="add"&&s.fd<0{
    ttyAddedAt=time.Now();ttyAddedPort=ev.port;fastSince=ttyAddedAt;nextRetry=time.Time{}
   }
  })
  if s.fd>=0&&!now.Before(nextCheck){
   nextCheck=now.Add(time.Second)
   if identity,err:=serialUSBIdentity(s.port);err!=nil||identity!=s.identity{markDisconnected("USB disconnected or identity changed")}
  }
  if s.fd<0{
   if disconnectedAt.IsZero(){disconnectedAt=now;fastSince=now;nextRetry=time.Time{}}
   if !now.Before(nextRetry){
    nextRetry=now.Add(serialRetryInterval(now,fastSince))
    if opened,err:=s.reconnectSerial(baud,access);err==nil{
     s.fd=opened;openedAt:=time.Now();trigger:="poll";var eventDelay *int64
     if !ttyAddedAt.IsZero()&&ttyAddedPort==s.port{ms:=openedAt.Sub(ttyAddedAt).Milliseconds();eventDelay=&ms;trigger="tty_add"}
     elapsed:=openedAt.Sub(disconnectedAt).Milliseconds()
     s.mu.Lock();s.connected=true;s.reconnects++;s.lastReconnectMS=elapsed;s.lastTTYAddToOpenMS=eventDelay;s.lastReconnectTrigger=trigger;s.mu.Unlock()
     s.event(fmt.Sprintf("same USB device reconnected; trigger=%s downtime_ms=%d",trigger,elapsed))
     if eventDelay!=nil{s.event(fmt.Sprintf("tty add observed to serial configured: %d ms",*eventDelay))}
     disconnectedAt=time.Time{};ttyAddedAt=time.Time{};ttyAddedPort="";nextCheck=openedAt.Add(time.Second);nextRetry=time.Time{}
    }
   }
  }
  // Read immediately on a successful reopen, not on the next polling tick.
  if s.fd>=0{
   n,err:=syscall.Read(s.fd,buf)
   if n>0{readData=true;s.mu.Lock();s.appendLocked(buf[:n],time.Now(),true);s.mu.Unlock()}
   if err!=nil&&err!=syscall.EAGAIN&&err!=syscall.EWOULDBLOCK&&err!=syscall.EINTR{markDisconnected("serial read interrupted; attempting same-device reconnect")}
  }
  s.ioMu.Unlock()
  s.mu.Lock();s.pruneLocked(time.Now());s.mu.Unlock()
  // Drain available data without a fixed 10ms pause per 4KiB at high baud.
  if readData{continue}
  select{case <-s.stop:return;case <-time.After(time.Millisecond):}
 }
}
func activeSerialAtPort(port string)*serialCapture{
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 s:=serialCaptureState.sessions[port];if s==nil{return nil}
 select{case <-s.done:return nil;default:return s}
}
func serialCaptureBusy(port string)bool{return activeSerialAtPort(port)!=nil}
// Suspend only the matching enrolled port, and retain its existing history.
// Fabric execution serializes device operations; no concurrent job can claim it.
func suspendSerialForTool(port string)(func(),error){
 s:=activeSerialAtPort(port);if s==nil{return func(){},nil}
 s.ioMu.Lock()
 if s.port!=port{s.ioMu.Unlock();return nil,errors.New("serial port changed during tool acquisition; refresh inventory")}
 s.closeLocked();s.event("serial suspended for exclusive device tool")
 return func(){s.event("exclusive device tool released; reconnect pending");s.ioMu.Unlock()},nil
}
// Only enrollment settings persist across a restart, never the rolling logs.
// Caller holds serialCaptureState; stopped or finite captures are not enrolled.
type serialEnrollment struct{ID,Port,Identity,Baud string;ByteLimit int}
func saveSerialEnrollmentsLocked(exclude string)error{
 rows:=[]serialEnrollment{}
 for _,s:=range serialCaptureState.sessions{
  if !s.rolling||s.id==exclude{continue}
  select{case <-s.stop:continue;default:}
  rows=append(rows,serialEnrollment{s.id,s.port,s.identity,s.baud,s.limit()})
 }
 data,err:=json.Marshal(rows);if err!=nil{return err}
 if err=os.MkdirAll(dataDir,0700);err!=nil{return err}
 f,err:=os.CreateTemp(dataDir,"serial-enrollments-*");if err!=nil{return err}
 name:=f.Name();defer os.Remove(name)
 if _,err=f.Write(data);err!=nil{f.Close();return err}
 if err=f.Sync();err!=nil{f.Close();return err}
 if err=f.Close();err!=nil{return err}
 return os.Rename(name,filepath.Join(dataDir,"serial-enrollments.json"))
}
func restoreSerialEnrollments()error{
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 data,err:=os.ReadFile(filepath.Join(dataDir,"serial-enrollments.json"))
 if os.IsNotExist(err){return nil};if err!=nil{return err}
 if len(data)>64*1024{return errors.New("serial enrollment file exceeds limit")}
 var rows []serialEnrollment;if err=json.Unmarshal(data,&rows);err!=nil{return err}
 if len(rows)>serialMaxSessions{return errors.New("serial enrollment limit exceeded")}
 if serialCaptureState.sessions==nil{serialCaptureState.sessions=make(map[string]*serialCapture)}
 for _,r:=range rows{
  baud,e:=serialBaud(r.Baud)
  if e!=nil||!smokeJobPattern.MatchString(r.ID)||!esp32PortName.MatchString(r.Port)||r.Identity==""||len(r.Identity)>1024{continue}
  if serialCaptureState.sessions[r.Port]!=nil{continue}
  if r.ByteLimit==0{r.ByteLimit=serialRollingDefault};if r.ByteLimit<64*1024||r.ByteLimit>serialRollingMax{continue}
  s:=&serialCapture{id:r.ID,port:r.Port,identity:r.Identity,baud:r.Baud,started:time.Now(),rolling:true,byteLimit:r.ByteLimit,fd:-1,stop:make(chan struct{}),done:make(chan struct{})}
  serialCaptureState.sessions[r.Port]=s;go s.run(baud)
 }
 return nil
}
func startSerialCapture(jobID,port,baudValue,durationValue string)(string,error){return startSerialCaptureWithLimit(jobID,port,baudValue,durationValue,"")}
func startSerialCaptureWithLimit(jobID,port,baudValue,durationValue,limitValue string)(string,error){
 if !smokeJobPattern.MatchString(jobID){return "",errors.New("invalid capture identity")}
 baud,err:=serialBaud(baudValue);if err!=nil{return "",err}
 rolling:=durationValue=="rolling"
 limit:=serialBufferLimit;if rolling{limit,err=rollingSerialLimit(limitValue);if err!=nil{return "",err}}
 seconds,err:=strconv.Atoi(durationValue);if !rolling&&(err!=nil||seconds<10||seconds>1800){return "",errors.New("capture duration must be 10–1800 seconds or rolling")}
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 if serialCaptureState.sessions==nil{serialCaptureState.sessions=make(map[string]*serialCapture)}
 if old:=serialCaptureState.sessions[port];old!=nil{select{case <-old.done:default:return "",errors.New("serial capture already active on this port")}}
 if len(serialCaptureState.sessions)>=serialMaxSessions&&serialCaptureState.sessions[port]==nil{return "",errors.New("builder serial session limit reached")}
 identity,err:=serialUSBIdentity(port);if err!=nil{return "",err}
 access:=syscall.O_RDONLY;if rolling{access=syscall.O_RDWR}
 fd,err:=openSerialMode(port,identity,baud,access);if err!=nil{return "",err}
 now:=time.Now();deadline:=time.Time{};if !rolling{deadline=now.Add(time.Duration(seconds)*time.Second)}
 s:=&serialCapture{id:jobID,port:port,identity:identity,baud:baudValue,started:now,deadline:deadline,connected:true,rolling:rolling,byteLimit:limit,fd:fd,stop:make(chan struct{}),done:make(chan struct{})}
 serialCaptureState.sessions[port]=s
 if rolling{if err=saveSerialEnrollmentsLocked("");err!=nil{delete(serialCaptureState.sessions,port);syscall.Close(fd);return "",fmt.Errorf("persist serial enrollment: %w",err)}}
 go s.run(baud)
 return fmt.Sprintf("Serial capture %s armed on %s at %s baud; mode=%s, retention up to 60 minutes / %d KiB",jobID,port,baudValue,durationValue,limit/1024),nil
}
func getSerialCapture(id string)(*serialCapture,error){
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 for _,s:=range serialCaptureState.sessions{if s.id==id{return s,nil}}
 return nil,errors.New("serial capture not found on this builder")
}
func listSerialCaptures(c config,jobID string)(string,error){
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 rows:=[]map[string]any{}
 for _,s:=range serialCaptureState.sessions{
  s.mu.Lock();s.pruneLocked(time.Now());rows=append(rows,map[string]any{"capture_id":s.id,"port":s.port,"baud":s.baud,"rolling":s.rolling,"active":s.ended.IsZero(),"connected":s.connected,"retained_bytes":len(s.log),"byte_limit":s.limit(),"expired_bytes":s.expired,"rolling_bytes_discarded":s.dropped,"started_at":s.started,"reconnects":s.reconnects,"last_reconnect_ms":s.lastReconnectMS,"last_tty_add_to_open_ms":s.lastTTYAddToOpenMS,"last_reconnect_trigger":s.lastReconnectTrigger});s.mu.Unlock()
 }
 payload,err:=json.Marshal(rows);if err!=nil{return "",err}
 if err=uploadFabricAsset(c,jobID,"serial-sessions.json","application/json",payload);err!=nil{return "",err}
 return fmt.Sprintf("%d serial sessions",len(rows)),nil
}
// Keep the original structured capture intact; provide a companion text log
// suitable for support tickets. NUL bytes are rendered explicitly rather than
// silently removed (reset/baud transitions may contain binary data).
func serialSupportLog(raw []byte) []byte {
 return []byte(strings.ReplaceAll(strings.ToValidUTF8(string(raw),"\uFFFD"),"\x00","\\x00"))
}
func readSerialCapture(c config,jobID,id string)(string,error){
 s,err:=getSerialCapture(id);if err!=nil{return "",err}
 s.mu.Lock()
 s.pruneLocked(time.Now())
 raw:=append([]byte(nil),s.log...)
 report:=map[string]any{"capture_id":s.id,"port":s.port,"baud":s.baud,"started_at":s.started,"deadline":s.deadline,"ended_at":s.ended,"active":s.ended.IsZero(),"connected":s.connected,"device_bytes_received":s.received,"rolling_bytes_discarded":s.dropped,"expired_bytes":s.expired,"rolling":s.rolling,"retention_seconds":3600,"byte_limit":s.limit(),"reconnects":s.reconnects,"last_reconnect_ms":s.lastReconnectMS,"last_tty_add_to_open_ms":s.lastTTYAddToOpenMS,"last_reconnect_trigger":s.lastReconnectTrigger,"log":strings.ToValidUTF8(string(raw),"\uFFFD")}
 received:=s.received;s.mu.Unlock()
 if !utf8.Valid(raw){report["raw_log_base64"]=base64.StdEncoding.EncodeToString(raw)}
 payload,err:=json.MarshalIndent(report,"","  ");if err!=nil{return "",err}
 if err=uploadFabricAsset(c,jobID,"serial-capture.json","application/json",payload);err!=nil{return "",err}
 if len(raw)>0{if err=uploadFabricAsset(c,jobID,"serial-capture.log","text/plain",serialSupportLog(raw));err!=nil{return "",err}}
 return fmt.Sprintf("Serial capture %s: %d device bytes received; %d retained log bytes",id,received,len(raw)),nil
}
func stopSerialCapture(id string)(string,error){
 s,err:=getSerialCapture(id);if err!=nil{return "",err}
 if s.rolling{serialCaptureState.Lock();err=saveSerialEnrollmentsLocked(s.id);if err==nil{s.once.Do(func(){close(s.stop)})};serialCaptureState.Unlock();if err!=nil{return "",fmt.Errorf("remove serial enrollment: %w",err)}}else{s.once.Do(func(){close(s.stop)})}
 select{case <-s.done:return "Serial capture stopped; retained buffer available",nil;case <-time.After(2*time.Second):return "",errors.New("serial capture stop timed out")}
}
