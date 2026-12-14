package main

import (
 "context"
 "bufio"
 "encoding/binary"
 "io"
 "mime/multipart"
 "net/textproto"
 "crypto/tls"
 "encoding/json"
 "fmt"
 "log"
 "net"
 "net/http"
 "os"
 "os/exec"
 "path/filepath"
 "strings"
 "sync"
 "time"
 "strconv"
)

var dashboardState struct {
 sync.Mutex
 heartbeat time.Time
 active map[string]any
 history []map[string]any
}
var cameraLock sync.Mutex
var cameraDiscoveryCache struct{sync.Mutex; cameras []cameraInfo; at time.Time}
var cameraView struct {
 pipelineMode string
 depth []byte
 sync.Mutex
 id string
 frame []byte
 lensPosition *int
 whiteBalance *int
 exposure *int
 iso *int
 frameAt time.Time
 mode string
 cancel context.CancelFunc
 generation uint64
 sequence uint64
 captureFPS float64
 streamClients int
 captureConsumers int
 stopRequested bool
 livePreview bool
 fpsStart time.Time
 fpsFrames int
 previewError string
 previewSession uint64
 requestedFPS int
 effectiveFPS int
 recoveryStatus string
 captureAttempt uint64
 restartRequest uint64
 diagnostic cameraHostDiagnostic
 metrics captureStats
 frameExpires time.Time
}
func dashHeartbeat(){dashboardState.Lock();dashboardState.heartbeat=time.Now();dashboardState.Unlock()}
func dashJobStart(j fabricJob) func(bool){
 dashboardState.Lock()
 started:=time.Now().UTC()
 item:=map[string]any{"id":j.ID,"steps":j.Steps,"source":"MainCreate","started":started,"result":"running"}
 dashboardState.active=item
 dashboardState.Unlock()
 return func(ok bool){
  dashboardState.Lock();defer dashboardState.Unlock()
  item["started"]=started.Format(time.RFC3339Nano);item["finished"]=time.Now().UTC();item["result"]="failed";if ok{item["result"]="completed"}
  dashboardState.active=nil
  dashboardState.history=append([]map[string]any{item},dashboardState.history...)
  pruneDashboardHistory()
  b,_:=json.Marshal(dashboardState.history)
  path:=filepath.Join(dataDir,"dashboard-history.json")
  if os.WriteFile(path+".tmp",b,0600)==nil{_ = os.Rename(path+".tmp",path)}
 }
}
func pruneDashboardHistory(){
 out:=[]map[string]any{}
 for _,item:=range dashboardState.history{
  t,e:=time.Parse(time.RFC3339Nano,fmt.Sprint(item["started"]));if e==nil&&time.Since(t)<7*24*time.Hour&&len(out)<2000{out=append(out,item)}
  
 }
 dashboardState.history=out
}
func dashJSON(w http.ResponseWriter,v any){w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(v)}
func dashStatus(w http.ResponseWriter,r *http.Request){
 c,e:=load()
 interfaces:=[]map[string]any{}
 ifs,_:=net.Interfaces();for _,i:=range ifs{if i.Flags&net.FlagLoopback!=0{continue};a,_:=i.Addrs();addresses:=[]string{};for _,x:=range a{addresses=append(addresses,x.String())};interfaces=append(interfaces,map[string]any{"name":i.Name,"mac":i.HardwareAddr.String(),"addresses":addresses,"up":i.Flags&net.FlagUp!=0})}
 ctx,cancel:=context.WithTimeout(r.Context(),3*time.Second);defer cancel()
 service,_:=os.ReadFile(filepath.Join(runnerDir,".service"))
 unit:=strings.TrimSpace(string(service));github:="not registered"
 if strings.HasPrefix(unit,"actions.runner.")&&strings.HasSuffix(unit,".service")&&!strings.ContainsAny(unit,"/\n "){
  github="registered; local service inactive"
  if exec.CommandContext(ctx,"/usr/bin/systemctl","is-active","--quiet",unit).Run()==nil{github="registered; local service active"}
 }
 dashboardState.Lock();heartbeat:=dashboardState.heartbeat;active:=dashboardState.active;dashboardState.Unlock()
 snap,_:=hostSnapshot(c);var host any;_ = json.Unmarshal(snap,&host)
 dashJSON(w,map[string]any{"hostname":hostname(),"version":version,"network":interfaces,"registered":e==nil,"controller":c.Controller,"heartbeat":heartbeat,"controller_online":!heartbeat.IsZero()&&time.Since(heartbeat)<2*time.Minute,"github":github,"github_service":unit,"host":host,"active":active})
}
// Only actual Fabric jobs and GitHub runner workers are shown, never general host processes.
func dashJobs(w http.ResponseWriter,r *http.Request){
 dashboardState.Lock()
 items:=[]map[string]any{}
 if dashboardState.active!=nil{item:=map[string]any{};for k,v:=range dashboardState.active{item[k]=v};item["source"]="MainCreate";items=append(items,item)}
 dashboardState.Unlock()
 // The official runner launches one Runner.Worker for a claimed job. Report
 // worker activity only if it belongs to this managed runner installation.
 entries,e:=os.ReadDir("/proc");if e!=nil{http.Error(w,"Runner activity unavailable",503);return}
 for _,entry:=range entries{
  pid:=entry.Name();if _,e:=strconv.Atoi(pid);e!=nil{continue}
  exe,e:=os.Readlink(filepath.Join("/proc",pid,"exe"));if e!=nil||exe!=filepath.Join(runnerDir,"bin","Runner.Worker"){continue}
  ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second)
  elapsed,e:=exec.CommandContext(ctx,"/usr/bin/ps","-p",pid,"-o","etimes=").Output();cancel()
  if e!=nil{continue};seconds,e:=strconv.Atoi(strings.TrimSpace(string(elapsed)));if e!=nil{continue}
  items=append(items,map[string]any{"id":"GitHub worker "+pid,"source":"GitHub Actions","result":"running","started":time.Now().Add(-time.Duration(seconds)*time.Second).UTC()})
 }
 dashJSON(w,items)
}
func dashHistory(w http.ResponseWriter,r *http.Request){
 dashboardState.Lock();defer dashboardState.Unlock();pruneDashboardHistory()
 page,_:=strconv.Atoi(r.URL.Query().Get("page"));if page<1{page=1};pages:=(len(dashboardState.history)+19)/20;if pages<1{pages=1};if page>pages{page=pages}
 start:=(page-1)*20;end:=start+20;if end>len(dashboardState.history){end=len(dashboardState.history)}
 dashJSON(w,map[string]any{"items":dashboardState.history[start:end],"page":page,"pages":pages})
}
func dashDevices(w http.ResponseWriter,r *http.Request){d,e:=scanUSBSerial();if e!=nil{http.Error(w,"USB scan failed",503);return};dashJSON(w,d)}
func dashCameras(w http.ResponseWriter,r *http.Request){
 cameraView.Lock();mode,id:=cameraView.mode,cameraView.id;fps,clients,consumers:=cameraView.captureFPS,cameraView.streamClients,cameraView.captureConsumers;previewError,live:=cameraView.previewError,cameraView.livePreview;requested,effective,recovery:=cameraView.requestedFPS,cameraView.effectiveFPS,cameraView.recoveryStatus;metrics:=cameraView.metrics.snapshot();diagnostic:=cameraView.diagnostic;cameraView.Unlock();recording:=cameraRecordingStatus()
 // Avoid SDK discovery while the device is booted and in use.
 if mode!=""{cameraDiscoveryCache.Lock();cams:=cameraDiscoveryCache.cameras;cameraDiscoveryCache.Unlock();dashJSON(w,map[string]any{"mode":mode,"id":id,"cameras":cams,"capture_fps":fps,"stream_clients":clients,"capture_consumers":consumers,"error":previewError,"live_preview":live,"requested_fps":requested,"effective_fps":effective,"recovery_status":recovery,"recording":recording,"capture_metrics":metrics,"host_diagnostic":diagnostic});return}
 cameraDiscoveryCache.Lock();defer cameraDiscoveryCache.Unlock()
 if time.Since(cameraDiscoveryCache.at)<30*time.Second{dashJSON(w,map[string]any{"cameras":cameraDiscoveryCache.cameras,"mode":mode,"error":previewError,"capture_metrics":metrics,"host_diagnostic":diagnostic});return}
 if !cameraLock.TryLock(){dashJSON(w,map[string]any{"mode":mode,"id":id,"error":previewError,"cameras":cameraDiscoveryCache.cameras,"discovery_pending":true});return};defer cameraLock.Unlock()
 cams,e:=discoverCameras();msg:=previewError;if e!=nil{msg=e.Error();cams=cameraDiscoveryCache.cameras}else{cameraDiscoveryCache.cameras=cams;cameraDiscoveryCache.at=time.Now()}
 dashJSON(w,map[string]any{"cameras":cams,"mode":mode,"error":msg})
}
func dashFrame(w http.ResponseWriter,r *http.Request){
 cameraView.Lock()
 if !cameraView.frameExpires.IsZero()&&time.Now().After(cameraView.frameExpires){cameraView.frame=nil;cameraView.frameExpires=time.Time{}}
 if len(cameraView.frame)==0{cameraView.Unlock();http.Error(w,"No frame yet",404);return}
 if cameraView.lensPosition!=nil{w.Header().Set("X-Lens-Position",strconv.Itoa(*cameraView.lensPosition))};if cameraView.whiteBalance!=nil{w.Header().Set("X-White-Balance-K",strconv.Itoa(*cameraView.whiteBalance))};if cameraView.exposure!=nil{w.Header().Set("X-Exposure-US",strconv.Itoa(*cameraView.exposure))};if cameraView.iso!=nil{w.Header().Set("X-ISO",strconv.Itoa(*cameraView.iso))};w.Header().Set("X-Camera-ID",cameraView.id);w.Header().Set("X-Pipeline-Mode",cameraView.pipelineMode);w.Header().Set("Content-Type","image/jpeg");b:=cameraView.frame;cameraView.Unlock();_,_=w.Write(b)
}
func dashCameraControl(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||r.Header.Get("X-MainCreate-Preview")!="1"{http.Error(w,"Method not allowed",405);return}
 action,id:=r.URL.Query().Get("action"),r.URL.Query().Get("id")
 if action=="stop"{cameraView.Lock();if cameraView.mode=="preview"&&cameraView.cancel!=nil{cameraView.stopRequested=true;cancelUnusedPreviewLocked(time.Now())};cameraView.Unlock();dashJSON(w,map[string]bool{"ok":true});return}
 if e:=startCameraPreview(id,action);e!=nil{http.Error(w,e.Error(),409);return}
 dashJSON(w,map[string]bool{"ok":true})
}
// Called with cameraView locked; recorder locking follows the established
// cameraView -> recorder order used by frame publication and arm.
func cancelUnusedPreviewLocked(now time.Time){
 if cameraView.mode=="preview"&&cameraView.stopRequested&&cameraView.captureConsumers==0&&cameraView.cancel!=nil&&!recordingOwnsPreview(cameraView.previewSession,now)&&!diagnosticOwnsCamera(cameraView.id,now){cameraView.cancel()}
}
func startCameraPreview(id,action string)error{
 if !validCameraID(id)||(action!="snapshot"&&action!="live"){return fmt.Errorf("Invalid camera request")}
 if !cameraLock.TryLock(){return fmt.Errorf("Camera is busy; existing recording remains active")}
 cams,e:=discoverCameras();found:=false;for _,cam:=range cams{if cam.ID==id{found=true}}
 if e!=nil||!found{cameraLock.Unlock();return fmt.Errorf("Camera unavailable")}
 cameraDiscoveryCache.Lock();cameraDiscoveryCache.cameras=cams;cameraDiscoveryCache.at=time.Now();cameraDiscoveryCache.Unlock()
 duration:=5*time.Minute;if action=="snapshot"{duration=45*time.Second}
 ctx,cancel:=context.WithCancel(context.Background())
 expires:=time.Now().Add(duration)
 cameraView.Lock();cameraView.previewSession++;cameraView.diagnostic=cameraHostDiagnostic{};cameraView.metrics=captureStats{};cameraView.captureAttempt=0;cameraView.previewError="";cameraView.recoveryStatus="";cameraView.requestedFPS=0;cameraView.effectiveFPS=0;cameraView.mode="preview";cameraView.livePreview=action=="live";cameraView.stopRequested=false;cameraView.captureFPS=0;cameraView.fpsStart=time.Now();cameraView.fpsFrames=0;cameraView.id=id;cameraView.depth=nil;cameraView.pipelineMode="rgb";cameraView.frame=nil;cameraView.lensPosition=nil;cameraView.whiteBalance=nil;cameraView.exposure=nil;cameraView.iso=nil;cameraView.frameAt=time.Time{};cameraView.frameExpires=time.Time{};cameraView.cancel=cancel;session:=cameraView.previewSession;cameraView.Unlock()
 go func(){
  defer cameraLock.Unlock();defer cancel()
  // The preview timeout releases only the viewer lease. An armed recorder
  // or an in-flight capture still owns the underlying camera acquisition.
  go func(){ticker:=time.NewTicker(250*time.Millisecond);defer ticker.Stop();for{select{case <-ctx.Done():return;case now:=<-ticker.C:
   cameraView.Lock();if cameraView.previewSession==session{if !now.Before(expires){cameraView.stopRequested=true};cancelUnusedPreviewLocked(now)};cameraView.Unlock()
  }}}()
  defer func(){cameraDiscoveryCache.Lock();cameraDiscoveryCache.at=time.Now();cameraDiscoveryCache.Unlock()}()
  defer func(){cameraView.Lock();finishRecordingSession(cameraView.previewSession,"preview_ended");cameraView.mode="";cameraView.livePreview=false;cameraView.captureFPS=0;cameraView.cancel=nil;cameraView.depth=nil;if action=="live"{cameraView.frame=nil;cameraView.lensPosition=nil;cameraView.whiteBalance=nil;cameraView.exposure=nil;cameraView.iso=nil;cameraView.frameAt=time.Time{};cameraView.frameExpires=time.Time{}}else if len(cameraView.frame)>0{cameraView.frameExpires=time.Now().Add(5*time.Minute)};cameraView.Unlock()}()
  if e:=runPreview(ctx,id,action=="snapshot");e!=nil&&ctx.Err()==nil{log.Printf("camera preview: %v",e);cameraView.Lock();cameraView.previewError=e.Error();cameraView.Unlock()}
 }()
 return nil
}
// A published frame is immutable. Readers copy slice headers under the lock,
// then send outside it so a slow browser cannot block capture.
type previewMeta struct { Lens *int `json:"lens_position"`; WB *int `json:"white_balance_k"`; Exposure *int `json:"exposure_us"`; ISO *int `json:"iso"`; PipelineMode string `json:"pipeline_mode"`; NativeSequence *int64 `json:"native_sequence"`; DeviceTimeMS *float64 `json:"device_time_ms"`; USB string `json:"usb_speed"`; Encoder string `json:"encoder"`; SensorFPS float64 `json:"sensor_fps"`; EncodeMS float64 `json:"host_encode_ms"`; PipeWriteMS float64 `json:"previous_pipe_write_ms"` }
func publishPreview(b,depth []byte,meta previewMeta){
 cameraView.Lock();defer cameraView.Unlock()
 cameraView.frame=b;cameraView.depth=depth;cameraView.pipelineMode=meta.PipelineMode;if cameraView.pipelineMode==""{cameraView.pipelineMode="rgb"}
 cameraView.lensPosition=meta.Lens;cameraView.whiteBalance=meta.WB;cameraView.exposure=meta.Exposure;cameraView.iso=meta.ISO;cameraView.frameAt=time.Now();cameraView.sequence++;cameraView.metrics.observe(cameraView.frameAt,meta,len(b),cameraView.effectiveFPS,cameraView.captureAttempt);recordPreviewFrameMeasured(cameraView.previewSession,cameraView.id,b,cameraView.frameAt,cameraView.pipelineMode,meta,cameraView.effectiveFPS,cameraView.captureAttempt)
 diagnosticObserveCamera(cameraView.id,cameraView.frameAt,b)
 cameraView.fpsFrames++;if elapsed:=time.Since(cameraView.fpsStart);elapsed>=time.Second{cameraView.captureFPS=float64(cameraView.fpsFrames)/elapsed.Seconds();cameraView.fpsStart=time.Now();cameraView.fpsFrames=0}
}
func readPreviewPacket(r io.Reader)([]byte,error){var n uint32;if e:=binary.Read(r,binary.BigEndian,&n);e!=nil{return nil,e};if n>4*1024*1024{return nil,fmt.Errorf("preview packet too large")};b:=make([]byte,n);_,e:=io.ReadFull(r,b);return b,e}
func readPreviewJPEG(r *bufio.Reader)([]byte,error){
 var prev byte;var b []byte
 for{v,e:=r.ReadByte();if e!=nil{return nil,e};if len(b)==0{if prev==255&&v==216{b=[]byte{255,216}}}else{b=append(b,v);if prev==255&&v==217{return b,nil};if len(b)>4*1024*1024{return nil,fmt.Errorf("preview JPEG too large")}};prev=v}
}
// Each attempt owns a fresh subprocess and device connection.
func previewTarget(id string)(int,string,error){
 if !strings.HasPrefix(id,"depthai:"){return 30,"rgb",nil}
 s,e:=readCameraSettings(id);if e!=nil{return 0,"",e};fps:=s.PreviewFPS;if fps==0{fps=5};return fps,s.PipelineMode,nil
}
func previewFallback(requested,lastGood int)int{if lastGood>0&&lastGood<requested{return lastGood};if requested>5{return 5};return requested}
var errPreviewReconfigure=fmt.Errorf("preview configuration changed")
func runPreview(ctx context.Context,id string,single bool)error{
 requested,mode,e:=previewTarget(id);if e!=nil{return e}
 effective:=requested;failures:=0;hardware:=strings.HasPrefix(id,"depthai:")&&mode=="rgb"
 for ctx.Err()==nil{
  cameraView.Lock();cameraView.captureAttempt++;cameraView.metrics.event(time.Now(),"attempt_started",fmt.Sprintf("target=%d effective=%d hardware=%t",requested,effective,hardware),0);recordCaptureEvent(cameraView.previewSession,"attempt_started",fmt.Sprintf("target=%d effective=%d hardware=%t",requested,effective,hardware));cameraView.requestedFPS=requested;cameraView.effectiveFPS=effective;cameraView.captureFPS=0;cameraView.fpsFrames=0;cameraView.fpsStart=time.Now();cameraView.frame=nil;cameraView.depth=nil;cameraView.frameAt=time.Time{};cameraView.Unlock()
  started:=time.Now()
  e=runPreviewAttempt(ctx,id,single,requested,effective,mode,hardware)
  if e==nil||ctx.Err()!=nil{return e}
  cameraView.Lock();hadFrames:=!cameraView.frameAt.IsZero();cameraView.metrics.event(time.Now(),"attempt_ended",e.Error(),0);recordCaptureEvent(cameraView.previewSession,"attempt_ended",e.Error());cameraView.Unlock();log.Printf("camera preview attempt ended: %s (target=%d effective=%d hardware=%t had_frames=%t): %v",id,requested,effective,hardware,hadFrames,e)
  if hadFrames&&time.Since(started)>30*time.Second{failures=0}
  if e!=errPreviewReconfigure{diag:=collectCameraHostDiagnostic(id);cameraView.Lock();cameraView.diagnostic=diag;recordHostDiagnostic(cameraView.previewSession,diag);cameraView.Unlock()}
  next,nextMode,err:=previewTarget(id);if err!=nil{return err}
  if e==errPreviewReconfigure||next!=requested||nextMode!=mode{
   requested,mode=next,nextMode;effective=requested;failures=0;hardware=strings.HasPrefix(id,"depthai:")&&mode=="rgb"
   cameraView.Lock();cameraView.recoveryStatus="Applying camera settings";cameraView.Unlock()
  }else{
   failures++;if single&&!hardware{return e}
   // Transport loss is not evidence that the encoder or FPS is unsupported.
   if hardware&&!hadFrames&&!isCameraLinkError(e){hardware=false;cameraView.Lock();cameraView.metrics.event(time.Now(),"encoder_fallback","Hardware encoder did not deliver frames; using host JPEG",0);recordCaptureEvent(cameraView.previewSession,"encoder_fallback","Hardware encoder did not deliver frames; using host JPEG");cameraView.Unlock()}
   if failures>=4{return fmt.Errorf("Camera recovery failed at %d FPS: %w",effective,e)}
   // Retry at the exact requested capture rate; never silently lower FPS.
   cameraView.Lock();cameraView.recoveryStatus=fmt.Sprintf("Recovering camera (%d/3), target %d FPS, using %d FPS: %v",failures,requested,effective,e);cameraView.Unlock()
  }
  select{case <-ctx.Done():return ctx.Err();case <-time.After(2*time.Second):}
 }
 return ctx.Err()
}
func runPreviewAttempt(ctx context.Context,id string,single bool,requested,effective int,mode string,hardware bool)(result error){
 ctx,cancel:=context.WithCancel(ctx);defer cancel()
 var cmd *exec.Cmd
 isDepth:=strings.HasPrefix(id,"depthai:")
 cameraView.Lock();restart:=cameraView.restartRequest;cameraView.Unlock()
 if isDepth{cmd=cameraCommand(ctx,cameraPython,"-I","-c",depthaiPreviewScript,strings.TrimPrefix(id,"depthai:"),cameraSettingsPath(id),strconv.Itoa(requested),strconv.Itoa(effective),mode,strconv.FormatBool(hardware))}else{
 cmd=cameraCommand(ctx,cameraFFmpeg,"-nostdin","-loglevel","error","-f","v4l2","-i","/dev/"+strings.TrimPrefix(id,"uvc:"),"-vf","fps=30,scale=1280:720:force_original_aspect_ratio=decrease","-q:v","4","-f","image2pipe","-vcodec","mjpeg","pipe:1")}
 if isDepth{cmd.Env=append(cmd.Env,"DEPTHAI_RECONNECT_TIMEOUT=10000")}
 var diagnostic captureLogTail
 diagWriter:=io.MultiWriter(os.Stderr,&diagnostic)
 var pipe io.ReadCloser
 var writer *os.File
 var e error
 if isDepth{pipeFile,w,err:=os.Pipe();if err!=nil{return err};pipe=pipeFile;writer=w;cmd.ExtraFiles=[]*os.File{writer};cmd.Stdout=diagWriter}else{pipe,e=cmd.StdoutPipe();if e!=nil{return e}}
 defer pipe.Close();if writer!=nil{defer writer.Close()}
 cmd.Stderr=diagWriter
 if e=cmd.Start();e!=nil{return e};if writer!=nil{_ = writer.Close()};defer func(){_ = cmd.Process.Kill();_ = cmd.Wait();if result!=nil&&result!=errPreviewReconfigure{if tail:=diagnostic.text();tail!=""{result=fmt.Errorf("%w; camera SDK: %s",result,tail)}}}()
 watchDone:=make(chan struct{});defer close(watchDone)
 reason:=make(chan error,1)
 started:=time.Now()
 go func(){ticker:=time.NewTicker(500*time.Millisecond);defer ticker.Stop();for{select{
 case <-watchDone:return
 case <-ctx.Done():return
 case <-ticker.C:
  target,currentMode,e:=previewTarget(id);if e==nil&&(target!=requested||currentMode!=mode){reason<-errPreviewReconfigure;cancel();return}
  cameraView.Lock();at:=cameraView.frameAt;restartChanged:=cameraView.restartRequest!=restart;cameraView.Unlock()
  if restartChanged{reason<-errPreviewReconfigure;cancel();return}
  firstTimeout,stallTimeout:=cameraWatchdogLimits(isDepth)
  var err error
  if at.IsZero()&&time.Since(started)>firstTimeout{err=fmt.Errorf("Camera first-frame timeout (%s)",firstTimeout)}else if !at.IsZero()&&time.Since(at)>stallTimeout{err=fmt.Errorf("Camera stalled (no frames for %s)",stallTimeout)}else if isDepth&&!at.IsZero()&&time.Since(at)>2*time.Second{cameraView.Lock();cameraView.recoveryStatus="Waiting for DepthAI reconnect";cameraView.Unlock()}
  if err!=nil{reason<-err;cancel();return}
 }}}()
 reader:=bufio.NewReaderSize(pipe,128*1024)
 packetError:=func(err error)error{select{case why:=<-reason:return why;default:return fmt.Errorf("Camera frame transport: %w (see host service logs)",err)}}
 for{if ctx.Err()!=nil{return packetError(ctx.Err())};var b,depth []byte;var meta previewMeta
 if isDepth{raw,e:=readPreviewPacket(reader);if e!=nil{return packetError(e)};if e=json.Unmarshal(raw,&meta);e!=nil{return packetError(e)};b,e=readPreviewPacket(reader);if e!=nil{return packetError(e)};depth,e=readPreviewPacket(reader);if e!=nil{return packetError(e)}}else{b,e=readPreviewJPEG(reader);if e!=nil{return packetError(e)}}
 if len(b)<4||b[0]!=255||b[1]!=216||b[len(b)-2]!=255||b[len(b)-1]!=217{return fmt.Errorf("invalid preview JPEG")};publishPreview(b,depth,meta);cameraView.Lock();if effective<requested{cameraView.recoveryStatus=fmt.Sprintf("Fallback: requested %d FPS, using %d FPS",requested,effective)}else{cameraView.recoveryStatus=""};cameraView.Unlock();if single{return nil}
 }
}
func dashStream(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 cameraView.Lock();if cameraView.mode==""{cameraView.Unlock();http.Error(w,"Camera idle",404);return};id:=cameraView.id;cameraView.streamClients++;cameraView.Unlock()
 defer func(){cameraView.Lock();cameraView.streamClients--;cameraView.Unlock()}()
 controller:=http.NewResponseController(w);mw:=multipart.NewWriter(w);w.Header().Set("Content-Type","multipart/x-mixed-replace; boundary="+mw.Boundary());w.Header().Set("Cache-Control","no-store")
 ticker:=time.NewTicker(10*time.Millisecond);defer ticker.Stop();var last uint64;var lastAt time.Time
 for{select{case <-r.Context().Done():return;case <-ticker.C:
 cameraView.Lock();active:=cameraView.mode!=""&&cameraView.id==id&&!cameraView.stopRequested;b,seq,at:=cameraView.frame,cameraView.sequence,cameraView.frameAt;cameraView.Unlock()
 if !active{return};if len(b)==0||(seq==last&&at.Equal(lastAt)){continue}
 _=controller.SetWriteDeadline(time.Now().Add(3*time.Second));h:=make(textproto.MIMEHeader);h.Set("Content-Type","image/jpeg");h.Set("Content-Length",strconv.Itoa(len(b)));part,e:=mw.CreatePart(h);if e!=nil{return};if _,e=part.Write(b);e!=nil{return};if e=controller.Flush();e!=nil{return};last,lastAt=seq,at
 }}
}
const depthaiPreviewScript = depthaiExposureScript + `
import sys, os, json, struct, time, cv2, depthai as dai
target,settings_path,requested_fps,effective_fps,requested_mode,hardware_arg=sys.argv[1:]
hardware=hardware_arg=="true" and requested_mode=="rgb"
requested_fps,effective_fps=int(requested_fps),int(effective_fps)
frame_pipe=os.fdopen(3,"wb")
def emit(data):
    frame_pipe.write(struct.pack(">I",len(data)))
    frame_pipe.write(data)
def settings():
    try:
        with open(settings_path) as f: return json.load(f)
    except FileNotFoundError: return {"mode":"auto","exposure_us":2500,"iso":100,"compensation":0}
discovery_deadline=time.monotonic()+15
while True:
    devices=[d for d in dai.Device.getAllAvailableDevices() if d.deviceId==target]
    if len(devices)==1: break
    if time.monotonic()>=discovery_deadline: raise RuntimeError("Camera unavailable after rediscovery")
    time.sleep(0.5)
with dai.Device(devices[0]) as device:
    with dai.Pipeline(device) as p:
        previous=settings()
        target_fps=effective_fps
        usb_speed=str(device.getUsbSpeed())
        if hardware:
            camera=p.create(dai.node.Camera).build(dai.CameraBoardSocket.CAM_A)
            supported=autofocus_supported(device)
            apply_exposure(camera.initialControl,previous)
            apply_focus(camera.initialControl,previous,supported)
            apply_white_balance(camera.initialControl,previous)
            output=camera.requestOutput((1280,720),type=dai.ImgFrame.Type.NV12,fps=target_fps)
            encoder=p.create(dai.node.VideoEncoder)
            encoder.setDefaultProfilePreset(target_fps,dai.VideoEncoderProperties.Profile.MJPEG)
            encoder.setQuality(80)
            output.link(encoder.input)
            rgbq=encoder.out.createOutputQueue(maxSize=16,blocking=True)
            depthq=None
            controls=camera.inputControl.createInputQueue()
        else:
            rgbq,depthq,controls,supported=configure_pipeline(p,device,previous,target_fps,8,requested_mode!="rgb_depth")
        p.start()
        previous_write_ms=0.0
        check_at=0.0
        # Do not discard bursts of frames on every sensor setting update.
        while True:
            now=time.monotonic()
            if now>=check_at:
                current=settings()
                check_at=now+0.25
                if current.get("pipeline_mode","rgb") != requested_mode or (current.get("preview_fps") or 5) != requested_fps:
                    break
                if current != previous:
                    if controls is not None:
                        control=dai.CameraControl()
                        apply_exposure(control,current)
                        apply_focus(control,current,supported)
                        apply_white_balance(control,current)
                        controls.send(control)
                    previous=current
            if hardware:
                packet=rgbq.get()
                meta=frame_metadata(packet,supported)
                jpeg=packet.getData().tobytes()
                depth=None
                encode_ms=0.0
            else:
                import numpy as np
                depthpacket=depthq.get() if depthq is not None else None
                depth=depthpacket.getFrame() if depthpacket is not None else None
                if rgbq is not None:
                    packet=rgbq.get()
                    frame=packet.getCvFrame()
                    meta=frame_metadata(packet,supported)
                else:
                    packet=depthpacket
                    frame=cv2.applyColorMap(np.clip(depth.astype(np.float32)*255/5000,0,255).astype(np.uint8),cv2.COLORMAP_TURBO)
                    frame[depth==0]=0
                    meta={}
                encode_start=time.monotonic()
                ok,encoded=cv2.imencode(".jpg",frame,[cv2.IMWRITE_JPEG_QUALITY,80])
                if not ok: raise RuntimeError("JPEG encode failed")
                jpeg=encoded.tobytes()
                encode_ms=(time.monotonic()-encode_start)*1000
            meta["pipeline_mode"]=requested_mode
            meta["native_sequence"]=int(packet.getSequenceNum())
            meta["device_time_ms"]=packet.getTimestampDevice().total_seconds()*1000
            meta["usb_speed"]=usb_speed
            meta["encoder"]="device_mjpeg" if hardware else "host_jpeg"
            meta["host_encode_ms"]=encode_ms
            meta["previous_pipe_write_ms"]=previous_write_ms
            try: meta["sensor_fps"]=float(packet.getFps())
            except (AttributeError,RuntimeError): pass
            png=b""
            if depth is not None:
                ok,encoded=cv2.imencode(".png",depth,[cv2.IMWRITE_PNG_COMPRESSION,1])
                if not ok: raise RuntimeError("Depth encode failed")
                png=encoded.tobytes()
            write_start=time.monotonic()
            emit(json.dumps(meta).encode())
            emit(jpeg)
            emit(png)
            frame_pipe.flush()
            previous_write_ms=(time.monotonic()-write_start)*1000
`
func startDashboard() func(){
 addr:=getenv("MAIN_HOST_DASHBOARD_ADDR","0.0.0.0:8080")
 if addr=="off"{setDashboardHealth("disabled","","");return func(){}}
 _,port,e:=net.SplitHostPort(addr);if e!=nil{setDashboardHealth("error","","Invalid listener address");return func(){}}
 address:="https://"+net.JoinHostPort(hostname()+func()string{if strings.Contains(hostname(),"."){return ""};return ".local"}(),port)
 if b,e:=os.ReadFile(filepath.Join(dataDir,"dashboard-history.json"));e==nil{_ = json.Unmarshal(b,&dashboardState.history)}
 cert,e:=dashboardTLS();if e!=nil{setDashboardHealth("error",address,"TLS certificate unavailable");log.Printf("dashboard TLS: %v",e);return func(){}}
 listener,e:=net.Listen("tcp",addr);if e!=nil{setDashboardHealth("error",address,"Listener unavailable");log.Printf("dashboard listen: %v",e);return func(){}}
 mux:=http.NewServeMux()
 mux.HandleFunc("/",func(w http.ResponseWriter,r *http.Request){if r.URL.Path!="/"{http.NotFound(w,r);return};w.Header().Set("Content-Type","text/html; charset=utf-8");_,_=w.Write([]byte(strings.Replace(dashboardHTML,"</body>",`<p style="padding:12px"><a href="/diagnostics">Support bundles</a></p></body>`,1)))})
 mux.HandleFunc("/diagnostics",dashDiagnosticPage);mux.HandleFunc("/api/diagnostics",dashDiagnostics);mux.HandleFunc("/api/diagnostics/download",dashDiagnosticDownload)
 mux.HandleFunc("/api/camera/settings",dashCameraSettings);mux.HandleFunc("/api/status",dashStatus);mux.HandleFunc("/api/jobs",dashJobs);mux.HandleFunc("/api/history",dashHistory);mux.HandleFunc("/api/devices",dashDevices);mux.HandleFunc("/api/cameras",dashCameras);mux.HandleFunc("/api/frame",dashFrame);mux.HandleFunc("/api/stream",dashStream);mux.HandleFunc("/api/camera",dashCameraControl)
 server:=&http.Server{Addr:addr,ReadHeaderTimeout:5*time.Second,ReadTimeout:15*time.Second,WriteTimeout:30*time.Second,IdleTimeout:30*time.Second,TLSConfig:&tls.Config{MinVersion:tls.VersionTLS12,Certificates:[]tls.Certificate{cert}},Handler:dashboardAuth(mux,authenticateLinux)}
 setDashboardHealth("online",address,"")
 go func(){if e:=server.ServeTLS(listener,"","");e!=nil&&e!=http.ErrServerClosed{setDashboardHealth("error",address,"Web service stopped");log.Printf("dashboard: %v",e)}}()
 return func(){_ = server.Close();setDashboardHealth("offline",address,"")}
}
