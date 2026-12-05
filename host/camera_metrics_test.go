package main
import("testing";"time")
func TestCaptureMetrics(t *testing.T){
 var s captureStats;now:=time.Now();a,b,c:=int64(10),int64(11),int64(15);d,e,f:=float64(100),float64(133),float64(266)
 s.observe(now,previewMeta{NativeSequence:&a,DeviceTimeMS:&d,Encoder:"device_mjpeg",USB:"SUPER"},100,30,1)
 s.observe(now.Add(33*time.Millisecond),previewMeta{NativeSequence:&b,DeviceTimeMS:&e},100,30,1)
 s.observe(now.Add(time.Second),previewMeta{NativeSequence:&c,DeviceTimeMS:&f},100,30,1)
 s.observe(now.Add(2*time.Second),previewMeta{NativeSequence:&a,DeviceTimeMS:&d},100,30,2)
 if s.NativeDropped!=3||s.GapCount!=2||s.Attempts!=2||s.Frames!=4||s.Bytes!=400||s.NativeResets!=0||s.MaxDeviceGapMS!=133{t.Fatalf("metrics: %+v",s)}
}
