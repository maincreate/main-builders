package main

import (
 "context"
 "crypto/rand"
 "crypto/subtle"
 "encoding/hex"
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
var cameraView struct {
 sync.Mutex
 id string
 frame []byte
 mode string
 cancel context.CancelFunc
 generation uint64
}
func dashHeartbeat(){dashboardState.Lock();dashboardState.heartbeat=time.Now();dashboardState.Unlock()}
func dashJobStart(j fabricJob) func(bool){
 dashboardState.Lock()
 started:=time.Now().UTC()
 item:=map[string]any{"id":j.ID,"steps":j.Steps,"started":started,"result":"running"}
 dashboardState.active=item
 dashboardState.Unlock()
 return func(ok bool){
  dashboardState.Lock();defer dashboardState.Unlock()
  item["finished"]=time.Now().UTC();item["result"]="failed";if ok{item["result"]="completed"}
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
  if t,ok:=item["started"].(time.Time);ok&&time.Since(t)<7*24*time.Hour&&len(out)<2000{out=append(out,item)}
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
func dashProcesses(w http.ResponseWriter,r *http.Request){
 ctx,cancel:=context.WithTimeout(r.Context(),3*time.Second);defer cancel()
 b,e:=exec.CommandContext(ctx,"/usr/bin/ps","-eo","pid,comm,pcpu,pmem,etime","--sort=-pcpu").Output()
 if e!=nil{http.Error(w,"Process inventory unavailable",503);return}
 lines:=strings.Split(strings.TrimSpace(string(b)),"\n");if len(lines)>31{lines=lines[:31]}
 dashJSON(w,lines)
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
 if mode!=""{dashJSON(w,map[string]any{"mode":mode,"id":id});return}
 cams,e:=discoverCameras();msg:="";if e!=nil{msg=e.Error()}
 dashJSON(w,map[string]any{"cameras":cams,"mode":mode,"error":msg})
}
func dashFrame(w http.ResponseWriter,r *http.Request){
 cameraView.Lock();defer cameraView.Unlock()
 if len(cameraView.frame)==0{http.Error(w,"No frame yet",404);return}
 w.Header().Set("Content-Type","image/jpeg");_,_=w.Write(cameraView.frame)
}
func dashCameraControl(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||r.Header.Get("X-MainCreate-Preview")!="1"{http.Error(w,"Method not allowed",405);return}
 action,id:=r.URL.Query().Get("action"),r.URL.Query().Get("id")
 if action=="stop"{cameraView.Lock();if cameraView.mode=="preview"&&cameraView.cancel!=nil{cameraView.cancel()};cameraView.Unlock();dashJSON(w,map[string]bool{"ok":true});return}
 if !validCameraID(id)||(action!="snapshot"&&action!="live"){http.Error(w,"Invalid camera request",400);return}
 if !cameraLock.TryLock(){http.Error(w,"Camera is busy; existing recording remains active",409);return}
 cams,e:=discoverCameras();found:=false;for _,cam:=range cams{if cam.ID==id{found=true}}
 if e!=nil||!found{cameraLock.Unlock();http.Error(w,"Camera unavailable",503);return}
 duration:=5*time.Minute;if action=="snapshot"{duration=45*time.Second}
 ctx,cancel:=context.WithTimeout(context.Background(),duration)
 cameraView.Lock();cameraView.mode="preview";cameraView.id=id;cameraView.frame=nil;cameraView.cancel=cancel;cameraView.Unlock()
 go func(){
  defer cameraLock.Unlock();defer cancel()
  defer func(){cameraView.Lock();cameraView.mode="";cameraView.cancel=nil;cameraView.Unlock()}()
  if e:=runPreview(ctx,id,action=="snapshot");e!=nil&&ctx.Err()==nil{log.Printf("camera preview: %v",e)}
 }()
 dashJSON(w,map[string]bool{"ok":true})
}
func runPreview(ctx context.Context,id string,single bool)error{
 dir,e:=os.MkdirTemp(dataDir,"preview-");if e!=nil{return e};defer os.RemoveAll(dir)
 path:=filepath.Join(dir,"frame.jpg")
 var cmd *exec.Cmd
 if strings.HasPrefix(id,"depthai:"){
  cmd=cameraCommand(ctx,cameraPython,"-I","-c",depthaiPreviewScript,strings.TrimPrefix(id,"depthai:"),path)
 }else{
  args:=[]string{"-nostdin","-loglevel","error","-f","v4l2","-i","/dev/"+strings.TrimPrefix(id,"uvc:"),"-vf","fps=5,scale=1280:720:force_original_aspect_ratio=decrease","-q:v","4","-update","1","-atomic_writing","1","-y",path}
  cmd=cameraCommand(ctx,cameraFFmpeg,args...)
 }
 if e=cmd.Start();e!=nil{return e};done:=make(chan error,1);go func(){done<-cmd.Wait()}()
 ticker:=time.NewTicker(200*time.Millisecond);defer ticker.Stop()
 for{select{
 case e:=<-done:return e
 case <-ctx.Done():<-done;return ctx.Err()
 case <-ticker.C:
  b,e:=os.ReadFile(path);if e==nil&&len(b)>4&&len(b)<4*1024*1024&&b[0]==255&&b[1]==216&&b[len(b)-2]==255&&b[len(b)-1]==217{
   cameraView.Lock();cameraView.frame=b;cameraView.Unlock()
   if single{_ = cmd.Process.Kill();<-done;return nil}
  }
 }}
}
const depthaiPreviewScript = `
import sys, os, cv2, depthai as dai
target,path=sys.argv[1:]
devices=[d for d in dai.Device.getAllAvailableDevices() if d.deviceId==target]
if len(devices)!=1: raise RuntimeError("Camera unavailable")
with dai.Device(devices[0]) as device:
    with dai.Pipeline(device) as p:
        q=p.create(dai.node.Camera).build(dai.CameraBoardSocket.CAM_A).requestOutput((1280,720),type=dai.ImgFrame.Type.BGR888p,fps=5).createOutputQueue()
        p.start()
        for _ in range(5): q.get()
        while True:
            if cv2.imwrite(path+".tmp.jpg",q.get().getCvFrame()): os.replace(path+".tmp.jpg",path)
`
func startDashboard() func(){
 addr:=getenv("MAIN_HOST_DASHBOARD_ADDR","127.0.0.1:8080")
 if addr=="off"{return func(){}}
 // Local-only by default; remote access through authenticated SSH forwarding.
 host,_,e:=net.SplitHostPort(addr);if e!=nil||host!="127.0.0.1"{log.Print("dashboard requires loopback binding");return func(){}}
 if b,e:=os.ReadFile(filepath.Join(dataDir,"dashboard-history.json"));e==nil{_ = json.Unmarshal(b,&dashboardState.history)}
 // Random local session key delivered only through the owner-readable file.
 keyPath:=filepath.Join(dataDir,"dashboard-key")
 key,e:=os.ReadFile(keyPath);if e!=nil||len(key)!=64{raw:=make([]byte,32);if _,e=rand.Read(raw);e!=nil{return func(){}};key=[]byte(hex.EncodeToString(raw));if e=os.WriteFile(keyPath,key,0600);e!=nil{return func(){}}}
 mux:=http.NewServeMux()
 mux.HandleFunc("/",func(w http.ResponseWriter,r *http.Request){if r.URL.Path!="/"{http.NotFound(w,r);return};w.Header().Set("Content-Type","text/html; charset=utf-8");_,_=w.Write([]byte(dashboardHTML))})
 mux.HandleFunc("/api/status",dashStatus);mux.HandleFunc("/api/processes",dashProcesses);mux.HandleFunc("/api/history",dashHistory);mux.HandleFunc("/api/devices",dashDevices);mux.HandleFunc("/api/cameras",dashCameras);mux.HandleFunc("/api/frame",dashFrame);mux.HandleFunc("/api/camera",dashCameraControl)
 server:=&http.Server{Addr:addr,ReadHeaderTimeout:5*time.Second,ReadTimeout:10*time.Second,WriteTimeout:30*time.Second,IdleTimeout:30*time.Second,Handler:http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Cache-Control","no-store");w.Header().Set("X-Content-Type-Options","nosniff");w.Header().Set("X-Frame-Options","DENY");w.Header().Set("Referrer-Policy","no-referrer")
  _,password,ok:=r.BasicAuth();if !ok||subtle.ConstantTimeCompare([]byte(password),key)!=1{w.Header().Set("WWW-Authenticate",`Basic realm="MainCreate local builder"`);http.Error(w,"Unauthorized",401);return}
  mux.ServeHTTP(w,r)
 })}
 go func(){if e:=server.ListenAndServe();e!=nil&&e!=http.ErrServerClosed{log.Printf("dashboard: %v",e)}}()
 return func(){_ = server.Close()}
}
