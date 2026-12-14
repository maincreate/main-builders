package main
import("encoding/json";"errors";"fmt";"strconv";"sync";"time")
const recordingMaxBytes=256*1024*1024
const recordingRetention=10*time.Minute
type recordingEvent struct{JobID string `json:"job_id"`;Kind string `json:"kind"`;At time.Time `json:"at"`;NextFrameIndex int `json:"next_frame_index"`}
type cameraRecording struct{ID,CameraID string;Session uint64;FPS int;Start,Deadline,End,NextFrameAt time.Time;Reason string;Frames []liveSample;Bytes int;Events []recordingEvent;Metrics captureStats;SampleSkipped uint64;PerSecond []int;ReceivedPerSecond []int;HostDiagnostics []cameraHostDiagnostic}
var recorder struct{sync.Mutex;Current *cameraRecording}
func expireRecordingLocked(now time.Time){
 r:=recorder.Current;if r==nil{return};if r.End.IsZero()&&!now.Before(r.Deadline){r.End=r.Deadline;r.Reason="duration_elapsed"}
 if !r.End.IsZero()&&now.Sub(r.End)>recordingRetention{recorder.Current=nil}
}
func stopRecordingLocked(r *cameraRecording,why string,now time.Time){if r.End.IsZero(){r.End=now;r.Reason=why;time.AfterFunc(recordingRetention+time.Second,func(){recorder.Lock();defer recorder.Unlock();expireRecordingLocked(time.Now())})}}
func recordingOwnsPreview(session uint64,now time.Time)bool{
 recorder.Lock();defer recorder.Unlock();expireRecordingLocked(now)
 r:=recorder.Current
 return r!=nil&&r.Session==session&&r.End.IsZero()
}
func finishRecordingSession(session uint64,why string){recorder.Lock();defer recorder.Unlock();if r:=recorder.Current;r!=nil&&r.Session==session{stopRecordingLocked(r,why,time.Now())}}
func recordPreviewFrame(session uint64,id string,b []byte,at time.Time,mode string){recordPreviewFrameMeasured(session,id,b,at,mode,previewMeta{},0,0)}
func recordHostDiagnostic(session uint64,diag cameraHostDiagnostic){recorder.Lock();defer recorder.Unlock();if r:=recorder.Current;r!=nil&&r.Session==session&&r.End.IsZero(){if len(r.HostDiagnostics)>=4{r.HostDiagnostics=r.HostDiagnostics[1:]};r.HostDiagnostics=append(r.HostDiagnostics,diag)}}
func recordCaptureEvent(session uint64,kind,detail string){recorder.Lock();defer recorder.Unlock();if r:=recorder.Current;r!=nil&&r.Session==session&&r.End.IsZero(){r.Metrics.event(time.Now(),kind,detail,0)}}
func recordPreviewFrameMeasured(session uint64,id string,b []byte,at time.Time,mode string,meta previewMeta,effective int,attempt uint64){
 recorder.Lock();defer recorder.Unlock();expireRecordingLocked(at);r:=recorder.Current
 if r==nil||!r.End.IsZero()||r.Session!=session||r.CameraID!=id{return}
 r.Metrics.observe(at,meta,len(b),effective,attempt)
 second:=int(at.Sub(r.Start).Seconds());if second>=0&&second<241{for len(r.ReceivedPerSecond)<=second{r.ReceivedPerSecond=append(r.ReceivedPerSecond,0)};r.ReceivedPerSecond[second]++}
 interval:=time.Second/time.Duration(r.FPS);if (effective==0||effective>r.FPS)&&!r.NextFrameAt.IsZero()&&at.Add(2*time.Millisecond).Before(r.NextFrameAt){r.SampleSkipped++;return}
 if r.NextFrameAt.IsZero()||at.Sub(r.NextFrameAt)>interval{r.NextFrameAt=at.Add(interval)}else{r.NextFrameAt=r.NextFrameAt.Add(interval)}
 if len(b)>recordingMaxBytes-r.Bytes{stopRecordingLocked(r,"byte_limit",at);return}
 r.Frames=append(r.Frames,liveSample{b,at,mode});r.Bytes+=len(b);if second>=0&&second<241{for len(r.PerSecond)<=second{r.PerSecond=append(r.PerSecond,0)};r.PerSecond[second]++}
}
func recordFlashEvent(jobID,kind string){recorder.Lock();defer recorder.Unlock();now:=time.Now();expireRecordingLocked(now);if r:=recorder.Current;r!=nil&&r.End.IsZero()&&len(r.Events)<100{r.Events=append(r.Events,recordingEvent{jobID,kind,now.UTC(),len(r.Frames)})}}
func recordingReport(r *cameraRecording)map[string]any{
 var first,last time.Time;if len(r.Frames)>0{first=r.Frames[0].At;last=r.Frames[len(r.Frames)-1].At}
 end:=r.End;if end.IsZero(){end=time.Now()};span:=end.Sub(r.Start).Seconds();expected:=int(span*float64(r.FPS));tail:=0.0;if !last.IsZero(){tail=float64(end.Sub(last))/float64(time.Millisecond)}
 recorded:=append([]int(nil),r.PerSecond...);received:=append([]int(nil),r.ReceivedPerSecond...);for i:=len(recorded);i<int(span)&&i<241;i++{recorded=append(recorded,0)};for i:=len(received);i<int(span)&&i<241;i++{received=append(received,0)}
 return map[string]any{"recording_id":r.ID,"camera_id":r.CameraID,"requested_fps":r.FPS,"started_at":r.Start,"deadline":r.Deadline,"ended_at":r.End,"end_reason":r.Reason,"active":r.End.IsZero(),"frame_count":len(r.Frames),"first_frame_at":first,"last_frame_at":last,"bytes":r.Bytes,"byte_limit":recordingMaxBytes,"events":append([]recordingEvent(nil),r.Events...),"retention_seconds":int(recordingRetention.Seconds()),"capture_metrics":r.Metrics.snapshot(),"intentional_sample_skips":r.SampleSkipped,"recorded_frames_per_second":recorded,"received_frames_per_second":received,"expected_recorded_frames":expected,"recording_tail_gap_ms":tail,"host_diagnostics":append([]cameraHostDiagnostic(nil),r.HostDiagnostics...)}
}
func cameraRecordingStatus()map[string]any{recorder.Lock();defer recorder.Unlock();expireRecordingLocked(time.Now());if recorder.Current==nil{return nil};return recordingReport(recorder.Current)}
func armCameraRecording(c config,jobID,id,duration,fps,captureFPS string)(string,error){
 seconds,e:=strconv.Atoi(duration);if e!=nil||seconds<10||seconds>240{return "",errors.New("Recording duration must be 10–240 seconds")}
 rate,e:=strconv.Atoi(fps);if e!=nil||rate<1||rate>30||!validCameraID(id){return "",errors.New("Invalid camera or sample FPS")}
 recorder.Lock();expireRecordingLocked(time.Now());active:=recorder.Current!=nil&&recorder.Current.End.IsZero();recorder.Unlock();if active{return "",errors.New("An active recording already exists")}
 cameraView.Lock();mode:=cameraView.mode;activeID:=cameraView.id;cameraView.Unlock()
 if mode!=""&&(mode!="preview"||activeID!=id){return "",errors.New("Another camera session is active")}
 target:=0
 if captureFPS!=""{if !validCameraID(id){return "",errors.New("Invalid camera")};target,e=strconv.Atoi(captureFPS);if e!=nil||target<1{return "",errors.New("Invalid capture FPS")};s,e:=readCameraSettings(id);if e!=nil{return "",e};if !validPreviewFPS(s.PipelineMode,target){return "",errors.New("Capture FPS unsupported for current mode")};s.PreviewFPS=target;if e=writeCameraSettings(id,s);e!=nil{return "",e};cameraView.Lock();if cameraView.mode=="preview"&&cameraView.requestedFPS==target&&cameraView.effectiveFPS!=target{cameraView.restartRequest++};cameraView.Unlock()}
 if mode==""{if e=startCameraPreview(id,"live");e!=nil{return "",e}}
 cameraView.Lock()
 if cameraView.mode!="preview"||!cameraView.livePreview||cameraView.stopRequested||cameraView.id!=id{cameraView.Unlock();return "",errors.New("Selected camera does not own the live preview")}
 session:=cameraView.previewSession;cameraView.Unlock()
 // Wait for a real, recent frame before acknowledging that flash may proceed.
 readyDeadline:=time.Now().Add(75*time.Second)
 var readySince time.Time;var readyAttempt uint64
 for time.Now().Before(readyDeadline){
  cameraView.Lock()
  active:=cameraView.mode=="preview"&&cameraView.livePreview&&!cameraView.stopRequested&&cameraView.id==id&&cameraView.previewSession==session
  ready:=active&&cameraRateReady(target,cameraView.requestedFPS,cameraView.effectiveFPS,cameraView.captureFPS,cameraView.frameAt,time.Now())&&len(cameraView.frame)>4
  if !ready{readySince=time.Time{}}else if readySince.IsZero()||readyAttempt!=cameraView.captureAttempt{readySince=time.Now();readyAttempt=cameraView.captureAttempt}
  if ready&&(target==0||time.Since(readySince)>=2*time.Second){
   now:=time.Now();recorder.Lock();r:=&cameraRecording{ID:jobID,CameraID:id,Session:session,FPS:rate,Start:now,Deadline:now.Add(time.Duration(seconds)*time.Second)}
   recorder.Current=r;report:=recordingReport(r);recorder.Unlock();cameraView.Unlock()
   // Timer releases retained frames even if no more camera calls are made.
   time.AfterFunc(time.Duration(seconds)*time.Second+recordingRetention+time.Second,func(){recorder.Lock();defer recorder.Unlock();expireRecordingLocked(time.Now())})
   raw,_:=json.Marshal(report);if e=uploadFabricAsset(c,jobID,"recording.json","application/json",raw);e!=nil{_,_=stopCameraRecording(jobID);return "",e}
   return "Armed camera recording "+jobID+"; safe to begin firmware flash",nil
  }
  cameraView.Unlock();if !active{return cameraArmFailure(c,jobID,id,"Preview ended before recording was armed")};time.Sleep(100*time.Millisecond)
 }
 return cameraArmFailure(c,jobID,id,"Camera did not sustain the requested capture rate; recording not armed")
}
func stopCameraRecording(id string)(string,error){recorder.Lock();defer recorder.Unlock();expireRecordingLocked(time.Now());r:=recorder.Current;if r==nil||r.ID!=id{return "",errors.New("Recording not available")};stopRecordingLocked(r,"stopped",time.Now());return fmt.Sprintf("Recording stopped; %d frames retained",len(r.Frames)),nil}
func recordingPage(r *cameraRecording,start,stride,count int)([]liveSample,[]int){var samples []liveSample;var indexes []int;for i:=start;i<len(r.Frames)&&len(samples)<count;i+=stride{samples=append(samples,r.Frames[i]);indexes=append(indexes,i)};return samples,indexes}
func readCameraRecording(c config,jobID,id,startText,strideText,countText string)(string,error){
 start,e:=strconv.Atoi(startText);if e!=nil||start<0||start>100000{return "",errors.New("Invalid start index")}
 stride,e:=strconv.Atoi(strideText);if e!=nil||stride<1||stride>1000{return "",errors.New("Invalid stride")}
 count,e:=strconv.Atoi(countText);if e!=nil||count<0||count>4{return "",errors.New("Invalid frame count")}
 recorder.Lock();expireRecordingLocked(time.Now());r:=recorder.Current;if r==nil||r.ID!=id{recorder.Unlock();return "",errors.New("Recording not available or expired")}
 report:=recordingReport(r);samples,indexes:=recordingPage(r,start,stride,count);recorder.Unlock()
 times:=make([]time.Time,len(samples));for i,s:=range samples{times[i]=s.At.UTC()}
 report["sample_indexes"]=indexes;report["sample_timestamps"]=times;report["layout"]="row-major; 2 columns for multiple frames"
 if len(samples)>0{sheet,e:=liveSampleSheet(samples);if e!=nil{return "",e};if e=uploadFabricAsset(c,jobID,"recording-frames.jpg","image/jpeg",sheet);e!=nil{return "",e}}
 raw,_:=json.Marshal(report);if e=uploadFabricAsset(c,jobID,"recording.json","application/json",raw);e!=nil{return "",e}
 return fmt.Sprintf("Recording has %v frames; returned %d selected frames",report["frame_count"],len(samples)),nil
}
