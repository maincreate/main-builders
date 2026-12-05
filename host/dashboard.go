package main

import (
 "context"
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
 cameraView.Lock();mode,id:=cameraView.mode,cameraView.id;cameraView.Unlock()
 // Avoid SDK discovery while the device is booted and in use.
 if mode!=""{cameraDiscoveryCache.Lock();cams:=cameraDiscoveryCache.cameras;cameraDiscoveryCache.Unlock();dashJSON(w,map[string]any{"mode":mode,"id":id,"cameras":cams});return}
 cameraDiscoveryCache.Lock();defer cameraDiscoveryCache.Unlock()
 if time.Since(cameraDiscoveryCache.at)<30*time.Second{dashJSON(w,map[string]any{"cameras":cameraDiscoveryCache.cameras,"mode":mode});return}
 if !cameraLock.TryLock(){dashJSON(w,map[string]any{"mode":mode,"id":id});return};defer cameraLock.Unlock()
 cams,e:=discoverCameras();msg:="";if e!=nil{msg=e.Error()}else{cameraDiscoveryCache.cameras=cams;cameraDiscoveryCache.at=time.Now()}
 dashJSON(w,map[string]any{"cameras":cams,"mode":mode,"error":msg})
}
func dashFrame(w http.ResponseWriter,r *http.Request){
 cameraView.Lock();defer cameraView.Unlock()
 if !cameraView.frameExpires.IsZero()&&time.Now().After(cameraView.frameExpires){cameraView.frame=nil;cameraView.frameExpires=time.Time{}}
 if len(cameraView.frame)==0{http.Error(w,"No frame yet",404);return}
 if cameraView.lensPosition!=nil{w.Header().Set("X-Lens-Position",strconv.Itoa(*cameraView.lensPosition))};if cameraView.whiteBalance!=nil{w.Header().Set("X-White-Balance-K",strconv.Itoa(*cameraView.whiteBalance))};if cameraView.exposure!=nil{w.Header().Set("X-Exposure-US",strconv.Itoa(*cameraView.exposure))};if cameraView.iso!=nil{w.Header().Set("X-ISO",strconv.Itoa(*cameraView.iso))};w.Header().Set("X-Camera-ID",cameraView.id);w.Header().Set("X-Pipeline-Mode",cameraView.pipelineMode);w.Header().Set("Content-Type","image/jpeg");_,_=w.Write(cameraView.frame)
}
func dashCameraControl(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||r.Header.Get("X-MainCreate-Preview")!="1"{http.Error(w,"Method not allowed",405);return}
 action,id:=r.URL.Query().Get("action"),r.URL.Query().Get("id")
 if action=="stop"{cameraView.Lock();if cameraView.mode=="preview"&&cameraView.cancel!=nil{cameraView.cancel()};cameraView.Unlock();dashJSON(w,map[string]bool{"ok":true});return}
 if !validCameraID(id)||(action!="snapshot"&&action!="live"){http.Error(w,"Invalid camera request",400);return}
 if !cameraLock.TryLock(){http.Error(w,"Camera is busy; existing recording remains active",409);return}
 cams,e:=discoverCameras();found:=false;for _,cam:=range cams{if cam.ID==id{found=true}}
 if e!=nil||!found{cameraLock.Unlock();http.Error(w,"Camera unavailable",503);return}
 cameraDiscoveryCache.Lock();cameraDiscoveryCache.cameras=cams;cameraDiscoveryCache.at=time.Now();cameraDiscoveryCache.Unlock()
 duration:=5*time.Minute;if action=="snapshot"{duration=45*time.Second}
 ctx,cancel:=context.WithTimeout(context.Background(),duration)
 cameraView.Lock();cameraView.mode="preview";cameraView.id=id;cameraView.depth=nil;cameraView.pipelineMode="rgb";cameraView.frame=nil;cameraView.lensPosition=nil;cameraView.whiteBalance=nil;cameraView.exposure=nil;cameraView.iso=nil;cameraView.frameAt=time.Time{};cameraView.frameExpires=time.Time{};cameraView.cancel=cancel;cameraView.Unlock()
 go func(){
  defer cameraLock.Unlock();defer cancel()
  defer func(){cameraView.Lock();cameraView.mode="";cameraView.cancel=nil;cameraView.depth=nil;if action=="live"{cameraView.frame=nil;cameraView.lensPosition=nil;cameraView.whiteBalance=nil;cameraView.exposure=nil;cameraView.iso=nil;cameraView.frameAt=time.Time{};cameraView.frameExpires=time.Time{}}else if len(cameraView.frame)>0{cameraView.frameExpires=time.Now().Add(5*time.Minute)};cameraView.Unlock()}()
  if e:=runPreview(ctx,id,action=="snapshot");e!=nil&&ctx.Err()==nil{log.Printf("camera preview: %v",e)}
 }()
 dashJSON(w,map[string]bool{"ok":true})
}
func runPreview(ctx context.Context,id string,single bool)error{
 dir,e:=os.MkdirTemp(dataDir,"preview-");if e!=nil{return e};defer os.RemoveAll(dir)
 path:=filepath.Join(dir,"frame.jpg")
 var cmd *exec.Cmd
 if strings.HasPrefix(id,"depthai:"){
  cmd=cameraCommand(ctx,cameraPython,"-I","-c",depthaiPreviewScript,strings.TrimPrefix(id,"depthai:"),path,cameraSettingsPath(id))
 }else{
  args:=[]string{"-nostdin","-loglevel","error","-f","v4l2","-i","/dev/"+strings.TrimPrefix(id,"uvc:"),"-vf","fps=5,scale=1280:720:force_original_aspect_ratio=decrease","-q:v","4","-update","1","-atomic_writing","1","-y",path}
  cmd=cameraCommand(ctx,cameraFFmpeg,args...)
 }
 if e=cmd.Start();e!=nil{return e};done:=make(chan error,1);go func(){done<-cmd.Wait()}()
 ticker:=time.NewTicker(200*time.Millisecond);defer ticker.Stop()
 var previousMod time.Time
 for{select{
 case e:=<-done:return e
 case <-ctx.Done():<-done;return ctx.Err()
 case <-ticker.C:
  info,e:=os.Stat(path);if e!=nil||!info.ModTime().After(previousMod){continue};b,e:=os.ReadFile(path);if e==nil&&len(b)>4&&len(b)<4*1024*1024&&b[0]==255&&b[1]==216&&b[len(b)-2]==255&&b[len(b)-1]==217{
   var meta struct { Lens *int `json:"lens_position"`; WB *int `json:"white_balance_k"`; Exposure *int `json:"exposure_us"`; ISO *int `json:"iso"`; PipelineMode string `json:"pipeline_mode"` }
   if strings.HasPrefix(id,"depthai:"){if raw,e:=os.ReadFile(path+".meta");e==nil{_ = json.Unmarshal(raw,&meta)}}
   var depth []byte;if meta.PipelineMode=="depth"||meta.PipelineMode=="rgb_depth"{depth,_=os.ReadFile(path+".depth.png");if len(depth)>4*1024*1024{depth=nil}}
   previousMod=info.ModTime();cameraView.Lock();cameraView.depth=depth;cameraView.pipelineMode=meta.PipelineMode;if cameraView.pipelineMode==""{cameraView.pipelineMode="rgb"};cameraView.frame=b;cameraView.lensPosition=meta.Lens;cameraView.whiteBalance=meta.WB;cameraView.exposure=meta.Exposure;cameraView.iso=meta.ISO;cameraView.frameAt=time.Now();cameraView.Unlock()
   if single{_ = cmd.Process.Kill();<-done;return nil}
  }
 }}
}
const depthaiPreviewScript = depthaiExposureScript + `
import sys, os, json, cv2, depthai as dai
target,path,settings_path=sys.argv[1:]
def settings():
    try:
        with open(settings_path) as f: return json.load(f)
    except FileNotFoundError: return {"mode":"auto","exposure_us":2500,"iso":100,"compensation":0}
devices=[d for d in dai.Device.getAllAvailableDevices() if d.deviceId==target]
if len(devices)!=1: raise RuntimeError("Camera unavailable")
with dai.Device(devices[0]) as device:
    with dai.Pipeline(device) as p:
        previous=settings()
        rgbq,depthq,controls,supported=configure_pipeline(p,device,previous,5)
        p.start()
        for _ in range(10): camera_frame(rgbq,depthq,supported)
        while True:
            current=settings()
            if current.get("pipeline_mode","rgb") != previous.get("pipeline_mode","rgb"):
                raise RuntimeError("Camera mode changed; restart preview")
            if current != previous:
                if controls is not None:
                    control=dai.CameraControl()
                    apply_exposure(control,current)
                    apply_focus(control,current,supported)
                    apply_white_balance(control,current)
                    controls.send(control)
                previous=current
                for _ in range(5): camera_frame(rgbq,depthq,supported)
            frame,depth,meta=camera_frame(rgbq,depthq,supported)
            meta["pipeline_mode"]=current.get("pipeline_mode","rgb")
            if depth is not None:
                if not cv2.imwrite(path+".depth.tmp.png",depth): raise RuntimeError("Depth write failed")
                os.replace(path+".depth.tmp.png",path+".depth.png")
            with open(path+".meta.tmp","w") as f: json.dump(meta,f)
            os.replace(path+".meta.tmp",path+".meta")
            if cv2.imwrite(path+".tmp.jpg",frame): os.replace(path+".tmp.jpg",path)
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
 mux.HandleFunc("/",func(w http.ResponseWriter,r *http.Request){if r.URL.Path!="/"{http.NotFound(w,r);return};w.Header().Set("Content-Type","text/html; charset=utf-8");_,_=w.Write([]byte(dashboardHTML))})
 mux.HandleFunc("/api/camera/settings",dashCameraSettings);mux.HandleFunc("/api/status",dashStatus);mux.HandleFunc("/api/jobs",dashJobs);mux.HandleFunc("/api/history",dashHistory);mux.HandleFunc("/api/devices",dashDevices);mux.HandleFunc("/api/cameras",dashCameras);mux.HandleFunc("/api/frame",dashFrame);mux.HandleFunc("/api/camera",dashCameraControl)
 server:=&http.Server{Addr:addr,ReadHeaderTimeout:5*time.Second,ReadTimeout:15*time.Second,WriteTimeout:30*time.Second,IdleTimeout:30*time.Second,TLSConfig:&tls.Config{MinVersion:tls.VersionTLS12,Certificates:[]tls.Certificate{cert}},Handler:dashboardAuth(mux,authenticateLinux)}
 setDashboardHealth("online",address,"")
 go func(){if e:=server.ServeTLS(listener,"","");e!=nil&&e!=http.ErrServerClosed{setDashboardHealth("error",address,"Web service stopped");log.Printf("dashboard: %v",e)}}()
 return func(){_ = server.Close();setDashboardHealth("offline",address,"")}
}
