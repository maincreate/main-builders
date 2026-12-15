package main

import (
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "strconv"
 "sync"
 "time"
)

type diagnosticSample struct{at time.Time;kind string;data []byte}
type diagnosticSession struct{
 mu sync.Mutex
 evidence *diagnosticEvidence
 serialID string
 ownsSerial bool
 queue chan diagnosticSample
 done chan struct{}
 armed chan struct{}
 stopping bool
 reason string
 end time.Time
 nextFrame time.Time
 queuedBytes int
}
var diagnostics struct{sync.Mutex;current *diagnosticSession;starting bool}

func currentDiagnostic()*diagnosticSession{
 diagnostics.Lock();defer diagnostics.Unlock();return diagnostics.current
}
func (s *diagnosticSession) stop(reason string,at time.Time){
 s.mu.Lock();defer s.mu.Unlock()
 if s.stopping{return}
 s.stopping=true;s.reason=reason;s.end=at;close(s.queue)
}
func (s *diagnosticSession) enqueue(at time.Time,kind string,data []byte){
 s.mu.Lock();defer s.mu.Unlock()
 if s.stopping||at.Before(s.evidence.meta.Start)||!at.Before(s.evidence.meta.Deadline){return}
 if kind=="camera"{
  if at.Before(s.nextFrame){return}
  interval:=time.Second/time.Duration(s.evidence.meta.FPS)
  if s.nextFrame.IsZero()||at.Sub(s.nextFrame)>interval{s.nextFrame=at.Add(interval)}else{s.nextFrame=s.nextFrame.Add(interval)}
 }
 // The serial reader reuses its buffer. Camera JPEGs are immutable.
 if kind!="camera"{data=append([]byte(nil),data...)}
 if len(data)>32*1024*1024-s.queuedBytes{s.stopping=true;s.reason="capture_queue_byte_limit";s.end=at;close(s.queue);return}
 select{case s.queue<-diagnosticSample{at,kind,data}:s.queuedBytes+=len(data)
 default:
  s.stopping=true;s.reason="capture_queue_overrun";s.end=at;close(s.queue)
 }
}
func diagnosticObserveSerial(id string,at time.Time,data []byte,deviceData bool){
 if s:=currentDiagnostic();s!=nil&&s.serialID==id{kind:="serial";if !deviceData{kind="serial_event"};s.enqueue(at,kind,data)}
}
func diagnosticObserveCamera(id string,at time.Time,jpeg []byte){
 if s:=currentDiagnostic();s!=nil&&s.evidence.meta.CameraID==id{s.enqueue(at,"camera",jpeg)}
}
func diagnosticOwnsCamera(id string,now time.Time)bool{
 s:=currentDiagnostic();if s==nil||s.evidence.meta.CameraID!=id{return false}
 s.mu.Lock();defer s.mu.Unlock()
 return !s.stopping&&now.Before(s.evidence.meta.Deadline)
}
func (s *diagnosticSession) work(){
 defer close(s.done)
 var captureErr error
 for sample:=range s.queue{
  s.mu.Lock();s.queuedBytes-=len(sample.data);s.mu.Unlock()
  if captureErr!=nil{continue}
  switch sample.kind{
  case "serial","serial_event":
   captureErr=s.evidence.appendSerial(sample.at,sample.data)
   if captureErr==nil&&sample.kind=="serial_event"{s.evidence.mu.Lock();captureErr=s.evidence.addEventLocked(sample.at,"serial_event",string(sample.data));s.evidence.mu.Unlock()}
  case "camera":captureErr=s.evidence.appendFrame(sample.at,sample.data)
  case "note":
   s.evidence.mu.Lock();captureErr=s.evidence.addEventLocked(sample.at,"observation",string(sample.data));s.evidence.mu.Unlock()
  }
  if captureErr!=nil{s.stop("capture_error",sample.at)}
 }
 <-s.armed
 s.mu.Lock();end,reason,owns,serialID:=s.end,s.reason,s.ownsSerial,s.serialID;s.mu.Unlock()
 if owns{_,_=stopSerialCapture(serialID)}
 if captureErr!=nil{reason+=": "+captureErr.Error()}
 if e:=s.evidence.finish(end,reason);e!=nil{s.evidence.mu.Lock();s.evidence.meta.Reason=reason+": "+e.Error();s.evidence.mu.Unlock()}
 _=packageDiagnosticEvidence(s.evidence.dir,s.evidence.meta,s.evidence.frames)
}
func packageDiagnosticEvidence(dir string,meta diagnosticMetadata,frames []diagnosticFrame)error{
 names:=[]string{"session.json","timeline.json","README.txt"}
 if meta.Port!=""{names=append(names,"serial.log")}
 meta.State="ready"
 if meta.Reason!="stopped"&&meta.Reason!="duration_elapsed"{meta.State="partial"}
 if meta.CameraID!=""{
  if e:=encodeDiagnosticVideo(dir,meta,frames);e!=nil{
   meta.State="partial";meta.Reason+="; video: "+e.Error()
   // Preserve raw frames locally for recovery, not in the normal export.
  }else{names=append(names,"recording.mp4")}
 }
 fail:=func(e error)error{meta.State="package_failed";meta.Reason+="; packaging: "+e.Error();_ = atomicDiagnosticJSON(filepath.Join(dir,"session.json"),meta);return e}
 meta.DurationSeconds=meta.End.Sub(meta.Start).Seconds()
 if e:=exportDiagnosticTimeline(dir,meta);e!=nil{return fail(e)}
 readme:="MainCreate diagnostic evidence\nTimeline event timestamps are UTC; elapsed_seconds uses the same zero point as recording.mp4. Seek to that offset in the video. Video may end up to one frame interval after the capture duration. Gray frames indicate missing camera evidence. Serial timestamps mark received chunks, not individual wire bytes. Timeline fault markers are inferred from recognizable serial text, not decoded crash causes. Consult serial.log for the complete captured text and session.json for capture status. Review sensitive content before sharing.\n"
 if e:=os.WriteFile(filepath.Join(dir,"README.txt"),[]byte(readme),0600);e!=nil{return fail(e)}
 if e:=atomicDiagnosticJSON(filepath.Join(dir,"session.json"),meta);e!=nil{return fail(e)}
 if _,e:=writeDiagnosticZIP(dir,names);e!=nil{return fail(e)}
 return nil
}
func startDiagnosticSession(id,port,baud,cameraID,fpsText,duration string)(string,error){
 if !smokeJobPattern.MatchString(id){return "",errors.New("invalid diagnostic session ID")}
 seconds,e:=strconv.Atoi(duration);if e!=nil||seconds<10||seconds>1800{return "",errors.New("diagnostic duration must be 10–1800 seconds")}
 fps:=15
 if cameraID!=""&&!validCameraID(cameraID){return "",errors.New("invalid camera ID")}
 if fpsText!=""{fps,e=strconv.Atoi(fpsText);if e!=nil||fps<1||fps>30{return "",errors.New("invalid camera frame rate")}}
 identityHash:=""
 if port!=""{if _,e=serialBaud(baud);e!=nil{return "",e};identity,err:=serialUSBIdentity(port);if err!=nil{return "",err};identityHash=diagnosticUSBIdentityHash(identity)}
 diagnostics.Lock()
 if diagnostics.starting{diagnostics.Unlock();return "",errors.New("another diagnostic session is starting")}
 if old:=diagnostics.current;old!=nil{select{case <-old.done:default:diagnostics.Unlock();return "",errors.New("another diagnostic session is active or finalizing")}}
 diagnostics.starting=true;diagnostics.Unlock()
 defer func(){diagnostics.Lock();diagnostics.starting=false;diagnostics.Unlock()}()
 serialID:=""
 owns:=false
 if port!=""{
  if existing:=activeSerialAtPort(port);existing!=nil{
   existing.mu.Lock();connected,rate:=existing.connected,existing.baud;existing.mu.Unlock()
   if !connected||rate!=baud||!existing.rolling{return "",errors.New("existing serial capture must be connected, rolling and use the requested baud")}
   serialID=existing.id
  }else{serialID=id;owns=true}
 }
 cameraID,cameraWarning:=resolveDiagnosticCamera(cameraID)
 if cameraID!=""{
  if e=prepareDiagnosticCamera(cameraID,port!="");e!=nil{
   cameraWarning="camera unavailable: "+e.Error();cameraID=""
  }
 }
 if cameraID==""{fps=0;if port==""{return "",errors.New("no evidence source available: "+cameraWarning)}}
 now:=time.Now()
 meta:=diagnosticMetadata{ID:id,Port:port,Baud:baud,USBIdentityHash:identityHash,CameraID:cameraID,CameraWarning:cameraWarning,FPS:fps,Start:now,Deadline:now.Add(time.Duration(seconds)*time.Second)}
 if e=reserveDiagnosticSession();e!=nil{return "",e}
 evidence,e:=newDiagnosticEvidence(diagnosticRoot(),meta);if e!=nil{return "",e}
 s:=&diagnosticSession{evidence:evidence,serialID:serialID,ownsSerial:owns,queue:make(chan diagnosticSample,256),done:make(chan struct{}),armed:make(chan struct{})}
 diagnostics.Lock();diagnostics.current=s;diagnostics.Unlock()
 // Start the worker before opening serial so even the first received chunk is
 // captured. The deadline is controlled by the diagnostic session.
 go s.work()
 if owns{if _,e=startSerialCapture(id,port,baud,duration);e!=nil{s.mu.Lock();s.ownsSerial=false;s.mu.Unlock();s.stop("serial_start_failed",time.Now());close(s.armed);return "",e}}
 close(s.armed)
 if cameraID!=""{go s.recoverCamera()}
 time.AfterFunc(time.Until(meta.Deadline),func(){s.stop("duration_elapsed",meta.Deadline)})
 msg:="Diagnostic session "+id+" recording; local evidence will be packaged automatically on stop"
 if cameraWarning!=""{msg+="; "+cameraWarning};return msg,nil
}
// If the underlying camera acquisition exhausts its own retries, keep the
// diagnostic window alive and attempt a fresh acquisition of the same camera.
func (s *diagnosticSession) recoverCamera(){
 ticker:=time.NewTicker(time.Second);defer ticker.Stop()
 for{select{case <-s.done:return;case <-ticker.C:
  s.mu.Lock();stopping:=s.stopping;s.mu.Unlock()
  if stopping||!time.Now().Before(s.evidence.meta.Deadline){return}
  cameraView.Lock();idle:=cameraView.mode=="";cameraView.Unlock()
  if idle{_ = startCameraPreview(s.evidence.meta.CameraID,"live")}
 }}
}
func stopDiagnosticSession(id string)(string,error){
 s:=currentDiagnostic();if s==nil||s.evidence.meta.ID!=id{return "",errors.New("active diagnostic session not found")}
 s.stop("stopped",time.Now())
 return "Diagnostic session "+id+" stopping and packaging",nil
}
func annotateDiagnosticSession(id,note string)(string,error){
 s:=currentDiagnostic();if s==nil||s.evidence.meta.ID!=id||len(note)==0||len(note)>2048{return "",errors.New("invalid session or observation")}
 s.mu.Lock();stopping:=s.stopping;s.mu.Unlock();if stopping{return "",errors.New("session is stopping")}
 s.enqueue(time.Now(),"note",[]byte(note));return "Observation queued",nil
}
func diagnosticStatus(id string)(diagnosticMetadata,error){
 var meta diagnosticMetadata
 if !smokeJobPattern.MatchString(id){return meta,errors.New("invalid diagnostic ID")}
 if s:=currentDiagnostic();s!=nil&&s.evidence.meta.ID==id{
  s.mu.Lock();stopping:=s.stopping;s.mu.Unlock()
  if !stopping{s.evidence.mu.Lock();meta=s.evidence.meta;s.evidence.mu.Unlock();return meta,nil}
  select{case <-s.done:default:s.evidence.mu.Lock();meta=s.evidence.meta;s.evidence.mu.Unlock();meta.State="finalizing";return meta,nil}
 }
 raw,e:=os.ReadFile(filepath.Join(diagnosticRoot(),id,"session.json"));if e!=nil{return meta,e}
 e=json.Unmarshal(raw,&meta);return meta,e
}
func diagnosticSessionStatus(c config,jobID,id string)(string,error){
 meta,e:=diagnosticStatus(id);if e!=nil{return "",e}
 raw,e:=json.MarshalIndent(meta,"","  ");if e!=nil{return "",e}
 if e=uploadFabricAsset(c,jobID,"diagnostic-session.json","application/json",raw);e!=nil{return "",e}
 return fmt.Sprintf("Diagnostic session %s: %s",id,meta.State),nil
}
