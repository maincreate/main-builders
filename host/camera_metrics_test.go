package main
import("testing";"time";"os/exec";"strings")
func TestCaptureMetrics(t *testing.T){
 var s captureStats;now:=time.Now();a,b,c:=int64(10),int64(11),int64(15);d,e,f:=float64(100),float64(133),float64(266)
 s.observe(now,previewMeta{NativeSequence:&a,DeviceTimeMS:&d,Encoder:"device_mjpeg",USB:"SUPER"},100,30,1)
 s.observe(now.Add(33*time.Millisecond),previewMeta{NativeSequence:&b,DeviceTimeMS:&e},100,30,1)
 s.observe(now.Add(time.Second),previewMeta{NativeSequence:&c,DeviceTimeMS:&f},100,30,1)
 s.observe(now.Add(2*time.Second),previewMeta{NativeSequence:&a,DeviceTimeMS:&d},100,30,2)
 if s.NativeDropped!=3||s.GapCount!=2||s.Attempts!=2||s.Frames!=4||s.Bytes!=400||s.NativeResets!=0||s.MaxDeviceGapMS!=133{t.Fatalf("metrics: %+v",s)}
}

func TestDepthAIPreviewScriptSyntax(t *testing.T){
 python,e:=exec.LookPath("python3");if e!=nil{t.Skip("python3 unavailable")}
 cmd:=exec.Command(python,"-c","import sys; compile(sys.stdin.read(), 'camera-preview', 'exec')")
 cmd.Stdin=strings.NewReader(depthaiPreviewScript);if b,e:=cmd.CombinedOutput();e!=nil{t.Fatalf("Python preview syntax: %v %s",e,b)}
}
func TestCaptureLogTail(t *testing.T){
 var tail captureLogTail;tail.Write([]byte(strings.Repeat("x",2048)));tail.Write([]byte("end"))
 if got:=tail.text();len(got)!=2048||!strings.HasSuffix(got,"end"){t.Fatalf("invalid tail length %d",len(got))}
}
func TestRecordingDoesNotDropAtTargetRate(t *testing.T){
 now:=time.Now();recorder.Lock();recorder.Current=&cameraRecording{ID:"test-fullrate",CameraID:"depthai:test",Session:2,FPS:30,Start:now,Deadline:now.Add(time.Minute)};recorder.Unlock()
 defer func(){recorder.Lock();recorder.Current=nil;recorder.Unlock()}()
 for i:=0;i<30;i++{recordPreviewFrameMeasured(2,"depthai:test",[]byte{1,2,3},now.Add(time.Duration(i)*32*time.Millisecond),"rgb",previewMeta{},30,1)}
 recorder.Lock();n:=len(recorder.Current.Frames);skipped:=recorder.Current.SampleSkipped;recorder.Unlock()
 if n!=30||skipped!=0{t.Fatalf("lost frame at target rate: %d kept, %d skipped",n,skipped)}
}
