//go:build linux

package main
import ("bytes";"testing";"time")
func TestSerialCaptureRing(t *testing.T){
 s:=&serialCapture{};now:=time.Unix(0,0)
 s.appendLocked(bytes.Repeat([]byte("a"),serialBufferLimit),now,true)
 s.appendLocked([]byte("panic: test"),now,true)
 if len(s.log)>serialBufferLimit||s.dropped==0||!bytes.Contains(s.log,[]byte("panic: test"))||s.received!=serialBufferLimit+11{t.Fatalf("ring invariant failed: size=%d dropped=%d received=%d",len(s.log),s.dropped,s.received)}
}
func TestSerialCaptureBaud(t *testing.T){
 if _,err:=serialBaud("115200");err!=nil{t.Fatal(err)}
 if _,err:=serialBaud("invalid");err==nil{t.Fatal("accepted arbitrary baud")}
}
