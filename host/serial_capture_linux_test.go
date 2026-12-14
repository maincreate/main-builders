//go:build linux

package main
import ("bytes";"testing";"time";"os";"path/filepath";"encoding/json";"syscall";"unsafe";"strconv")
func TestSerialCaptureRing(t *testing.T){
 s:=&serialCapture{};now:=time.Unix(0,0)
 s.appendLocked(bytes.Repeat([]byte("a"),serialBufferLimit),now,true)
 s.appendLocked([]byte("panic: test"),now,true)
 if len(s.log)>serialBufferLimit||s.dropped==0||!bytes.Contains(s.log,[]byte("panic: test"))||s.received!=serialBufferLimit+11{t.Fatalf("ring invariant failed: size=%d dropped=%d received=%d",len(s.log),s.dropped,s.received)}
}
func TestSerialCaptureBaud(t *testing.T){
 for _,rate:=range []uint32{50,9600,115200,921600,1152000,2000000,4000000,5000000,6000000,1234567,12000000}{
  got,err:=serialBaud(strconv.FormatUint(uint64(rate),10));if err!=nil||got!=rate{t.Fatalf("baud %d: got %d, %v",rate,got,err)}
 }
 for _,value:=range []string{"invalid","0","49","12000001","-1","+50","00050","1e6"," 9600"}{
  if _,err:=serialBaud(value);err==nil{t.Fatalf("accepted invalid baud %q",value)}
 }
}
func TestSerialBaudKernelReadback(t *testing.T){
 if unsafe.Sizeof(serialTermios2{})!=44{t.Fatal("unexpected Linux termios2 ABI")}
 fd,err:=syscall.Open("/dev/ptmx",syscall.O_RDWR|syscall.O_NOCTTY,0)
 if err!=nil{t.Skipf("no pseudo-terminal: %v",err)};defer syscall.Close(fd)
 for _,rate:=range []uint32{115200,2000000,6000000,12000000}{
  if err=configureSerialBaud(fd,rate);err!=nil{t.Fatalf("baud %d: %v",rate,err)}
 }
}

func TestSerialCaptureAgeRetention(t *testing.T){
 s:=&serialCapture{};now:=time.Unix(10000,0)
 s.appendLocked([]byte("old"),now.Add(-time.Hour),true)
 s.appendLocked([]byte("recent"),now.Add(-time.Minute),true)
 s.pruneLocked(now)
 if bytes.Contains(s.log,[]byte("old"))||!bytes.Contains(s.log,[]byte("recent"))||s.expired==0{t.Fatal("age retention failed")}
 s.pruneLocked(now.Add(time.Hour))
 if len(s.log)!=0||len(s.entries)!=0{t.Fatal("idle expiry failed")}
}

func TestSerialEnrollmentPersistence(t *testing.T){
 oldDir:=dataDir;dataDir=t.TempDir();defer func(){dataDir=oldDir}()
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 oldSessions:=serialCaptureState.sessions;defer func(){serialCaptureState.sessions=oldSessions}()
 serialCaptureState.sessions=map[string]*serialCapture{
 "/dev/ttyACM0":{id:"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",port:"/dev/ttyACM0",identity:"device-a",baud:"115200",rolling:true,stop:make(chan struct{})},
 "/dev/ttyACM1":{id:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",port:"/dev/ttyACM1",identity:"device-b",baud:"115200",stop:make(chan struct{})},
 }
 if err:=saveSerialEnrollmentsLocked("");err!=nil{t.Fatal(err)}
 file:=filepath.Join(dataDir,"serial-enrollments.json")
 data,err:=os.ReadFile(file);if err!=nil{t.Fatal(err)}
 var rows []serialEnrollment;if err=json.Unmarshal(data,&rows);err!=nil||len(rows)!=1||rows[0].Identity!="device-a"{t.Fatalf("unexpected enrollments %s %v",data,err)}
 if err:=saveSerialEnrollmentsLocked(rows[0].ID);err!=nil{t.Fatal(err)}
 data,err=os.ReadFile(file);if err!=nil||string(data)!="[]"{t.Fatalf("disable not persisted %s %v",data,err)}
}

func TestRollingSerialBufferLimit(t *testing.T){
 for _,v:=range []string{"","64","256","512","1024"}{if _,err:=rollingSerialLimit(v);err!=nil{t.Fatal(err)}}
 for _,v:=range []string{"0","8192","-1","NaN"}{if _,err:=rollingSerialLimit(v);err==nil{t.Fatal("accepted",v)}}
 s:=&serialCapture{byteLimit:64*1024};now:=time.Now()
 s.appendLocked(bytes.Repeat([]byte("x"),64*1024),now,true)
 s.appendLocked([]byte("recent"),now,true)
 if len(s.log)>s.limit()||s.dropped==0||!bytes.Contains(s.log,[]byte("recent")){t.Fatal("configured limit violated")}
}

func TestSerialSupportLog(t *testing.T){
 raw:=[]byte("startup\r\nGuru Meditation Error\n\x00\xff\n")
 want:=[]byte("startup\r\nGuru Meditation Error\n\\x00\uFFFD\n")
 if got:=serialSupportLog(raw);!bytes.Equal(got,want){t.Fatalf("support log %q, want %q",got,want)}
 if raw[len(raw)-2]!=0xff{t.Fatal("original evidence modified")}
}
