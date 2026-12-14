package main
import("testing";"time";"context")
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

func TestPreviewStopDoesNotCancelRecording(t *testing.T){
 now:=time.Now()
 ctx,cancel:=context.WithCancel(context.Background())
 defer cancel()
 cameraView.Lock()
 oldMode,oldStop,oldConsumers,oldSession,oldCancel:=cameraView.mode,cameraView.stopRequested,cameraView.captureConsumers,cameraView.previewSession,cameraView.cancel
 cameraView.mode="preview";cameraView.stopRequested=true;cameraView.captureConsumers=0;cameraView.previewSession=123;cameraView.cancel=cancel
 defer func(){cameraView.mode=oldMode;cameraView.stopRequested=oldStop;cameraView.captureConsumers=oldConsumers;cameraView.previewSession=oldSession;cameraView.cancel=oldCancel;cameraView.Unlock()}()
 recorder.Lock();old:=recorder.Current;recorder.Current=&cameraRecording{ID:"test",Session:123,Start:now,Deadline:now.Add(time.Minute)};recorder.Unlock()
 defer func(){recorder.Lock();recorder.Current=old;recorder.Unlock()}()
 cancelUnusedPreviewLocked(now)
 if ctx.Err()!=nil{t.Fatal("viewer stop cancelled an armed recording")}
 cancelUnusedPreviewLocked(now.Add(2*time.Minute))
 if ctx.Err()==nil{t.Fatal("expired recording kept stopped preview alive")}
}
