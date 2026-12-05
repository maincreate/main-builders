package main
import("testing";"time")
func TestRecordingPage(t *testing.T){
 r:=&cameraRecording{Frames:make([]liveSample,12)}
 s,i:=recordingPage(r,2,3,4);if len(s)!=4||i[0]!=2||i[3]!=11{t.Fatalf("page %v",i)}
 s,_=recordingPage(r,12,1,4);if len(s)!=0{t.Fatal("read past end")}
}
func TestRecordingBoundaries(t *testing.T){
 recorder.Lock();recorder.Current=&cameraRecording{ID:"test",CameraID:"depthai:test",Session:1,FPS:5,Deadline:time.Now().Add(time.Minute)};recorder.Unlock()
 defer func(){recorder.Lock();recorder.Current=nil;recorder.Unlock()}()
 now:=time.Now();recordPreviewFrame(2,"depthai:test",[]byte{1},now,"rgb");recordPreviewFrame(1,"depthai:test",[]byte{1},now,"rgb");recordPreviewFrame(1,"depthai:test",[]byte{2},now.Add(time.Millisecond),"rgb");recordPreviewFrame(1,"depthai:test",[]byte{3},now.Add(200*time.Millisecond),"rgb")
 recorder.Lock();n:=len(recorder.Current.Frames);recorder.Unlock();if n!=2{t.Fatalf("expected 2 frames, got %d",n)}
 finishRecordingSession(1,"preview_ended");if cameraRecordingStatus()["active"]!=false{t.Fatal("recording remains active")}
}
