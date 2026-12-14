package main

// Camera capture is intentionally on demand. No listener or background recorder.
import (
 "context"
 "syscall"
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "os/exec"
 "path/filepath"
 "regexp"
 "strings"
 "time"
)

const cameraPython = "/opt/maincreate/camera/venv/bin/python"
const cameraFFmpeg = "/usr/bin/ffmpeg"

// Only fixed package names and a fixed private environment may be installed.
func installCameraDependencies(backend string)(string,error){
 if backend!="depthai"&&backend!="uvc"{return "",errors.New("unsupported camera backend")}
 if os.Geteuid()!=0{return "",errors.New("camera dependency installation requires root")}
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Minute);defer cancel()
 cameraPackageMu.Lock();defer cameraPackageMu.Unlock()
 if err:=ensureBuilderFFmpegLocked(ctx);err!=nil{return "",err}
 if backend=="uvc"{return "Camera dependencies installed: uvc (FFmpeg and H.264 encoder verified)",nil}
 packages:=[]string{"python3-venv"}
 run:=func(path string,args ...string)error{cmd:=cameraCommand(ctx,path,args...);cmd.Env=append(cmd.Env,"DEBIAN_FRONTEND=noninteractive");return cmd.Run()}
 if err:=run("/usr/bin/apt-get","update");err!=nil{return "",fmt.Errorf("apt update: %w",err)}
 if err:=run("/usr/bin/apt-get",append([]string{"-o","DPkg::Lock::Timeout=120","install","-y"},packages...)...);err!=nil{return "",fmt.Errorf("camera packages: %w",err)}
 if backend=="depthai"{
  for _,p:=range []string{"/opt/maincreate","/opt/maincreate/camera","/opt/maincreate/camera/venv"}{
   if err:=os.Mkdir(p,0755);err!=nil&&!os.IsExist(err){return "",err}
   info,err:=os.Lstat(p);if err!=nil{return "",err};st,ok:=info.Sys().(*syscall.Stat_t);if !ok||st.Uid!=0||!info.IsDir()||info.Mode().Perm()&0022!=0{return "",errors.New("unsafe camera environment directory")}
  }
  if err:=run("/usr/bin/python3","-m","venv","/opt/maincreate/camera/venv");err!=nil{return "",err}
  if err:=run(cameraPython,"-I","-m","pip","--isolated","install","--only-binary=:all:","depthai==3.13.0","opencv-python-headless==4.12.0.88");err!=nil{return "",fmt.Errorf("DepthAI package installation: %w",err)}
  if err:=run(cameraPython,"-I","-c","import depthai, cv2; assert depthai.__version__ == \"3.13.0\"");err!=nil{return "",err}
 }
 return "Camera dependencies installed: "+backend,nil
}

var cameraIDPattern = regexp.MustCompile("^depthai:[A-Za-z0-9]{1,64}$|^uvc:video[0-9]{1,5}$")

type cameraInfo struct {
 ID string `json:"id"`
 Backend string `json:"backend"`
 Name string `json:"name"`
 Autofocus *bool `json:"autofocus,omitempty"`
 Modes []string `json:"modes"`
}
func validCameraID(id string) bool { return cameraIDPattern.MatchString(id) }

// The interpreter must be provisioned by an administrator in a root-owned
// environment; never execute a user-writable virtualenv from the host service.
const depthaiCameraScript = depthaiExposureScript + `
import sys, json
import depthai as dai
if sys.argv[1] == "discover":
    result=[]
    for d in dai.Device.getAllAvailableDevices():
        item={"id":"depthai:"+d.deviceId,"backend":"depthai","name":str(d.name)}
        try:
            with dai.Device(d) as device:
                item["autofocus"]=autofocus_supported(device)
                sockets={c.socket for c in device.getConnectedCameraFeatures()}
                item["modes"]=["rgb"] if dai.CameraBoardSocket.CAM_A in sockets else []
                if {dai.CameraBoardSocket.CAM_B,dai.CameraBoardSocket.CAM_C}.issubset(sockets):
                    item["modes"].append("depth")
                    if "rgb" in item["modes"]: item["modes"].append("rgb_depth")
        except Exception:
            pass
        result.append(item)
    print("MAINCREATE_JSON:"+json.dumps(result),flush=True)
else:
    import cv2
    import time
    target, directory, count = sys.argv[2], sys.argv[3], int(sys.argv[4])
    settings = json.loads(sys.argv[5])
    devices = [d for d in dai.Device.getAllAvailableDevices() if d.deviceId == target]
    if len(devices) != 1:
        raise RuntimeError("Selected DepthAI device unavailable")
    with dai.Device(devices[0]) as device:
        with dai.Pipeline(device) as pipeline:
            rgbq,depthq,controls,supported=configure_pipeline(pipeline,device,settings,10)
            pipeline.start()
            for _ in range(15): camera_frame(rgbq,depthq,supported)
            for i in range(count):
                frame,depth,meta=camera_frame(rgbq,depthq,supported)
                if depth is not None and not cv2.imwrite(directory+"/depth-%02d.png"%i,depth):
                    raise RuntimeError("Depth write failed")
                if not cv2.imwrite(directory+"/frame-%02d.jpg"%i,frame):
                    raise RuntimeError("Image write failed")
                if i+1<count: time.sleep(1)
            print("MAINCREATE_JSON:"+json.dumps({"usb_speed":str(device.getUsbSpeed()),"autofocus_supported":supported,**meta,"settings":settings,"pipeline_mode":settings.get("pipeline_mode","rgb"),"depth_units":"mm"}),flush=True)
`

// SDK diagnostics may be printed on stdout. Only accept the explicitly tagged result.
func cameraResult(data []byte)([]byte,error){
 for _,line:=range strings.Split(string(data),"\n"){
  if strings.HasPrefix(line,"MAINCREATE_JSON:"){raw:=[]byte(strings.TrimPrefix(line,"MAINCREATE_JSON:"));if json.Valid(raw){return raw,nil}}
 }
 return nil,errors.New("DepthAI did not return a valid structured result")
}
func cameraCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
 cmd := exec.CommandContext(ctx,path,args...)
 cmd.Env=[]string{"PATH=/usr/bin:/bin","LANG=C.UTF-8","HOME=/var/lib/maincreate","PYTHONNOUSERSITE=1"}
 cmd.WaitDelay=2*time.Second
 return cmd
}

// Keep SDK diagnostics bounded; stdout remains reserved for structured results.
func cameraProcessError(ctx context.Context, operation string, err error, diagnostic *captureLogTail) error {
 if err==nil{return nil}
 if ctx.Err()!=nil{err=fmt.Errorf("%w: %v",ctx.Err(),err)}
 if tail:=diagnostic.text();tail!=""{return fmt.Errorf("%s: %w; camera SDK: %s",operation,err,tail)}
 return fmt.Errorf("%s: %w",operation,err)
}

// Only V4L2 capture nodes with the video4linux USB driver are advertised.
// A webcam can expose several nodes; capture failures are reported explicitly.
func discoverCameras() ([]cameraInfo,error) {
 result:=[]cameraInfo{}
 entries,err:=filepath.Glob("/sys/class/video4linux/video*")
 if err!=nil{return nil,err}
 for _,entry:=range entries {
  id:="uvc:"+filepath.Base(entry)
  if !validCameraID(id){continue}
  driver,err:=filepath.EvalSymlinks(filepath.Join(entry,"device","driver"))
  if err!=nil||filepath.Base(driver)!="uvcvideo"{continue}
  name,_:=os.ReadFile(filepath.Join(entry,"name"))
  result=append(result,cameraInfo{ID:id,Backend:"uvc",Name:strings.TrimSpace(string(name)),Modes:[]string{"rgb"}})
 }
 if _,err:=os.Stat(cameraPython);err==nil {
  ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second)
  defer cancel()
  cmd:=cameraCommand(ctx,cameraPython,"-I","-c",depthaiCameraScript,"discover")
  var diagnostic captureLogTail;cmd.Stderr=&diagnostic
  data,err:=cmd.Output()
  if err!=nil{return result,cameraProcessError(ctx,"DepthAI discovery failed",err,&diagnostic)}
  var cameras []cameraInfo
  data,err=cameraResult(data);if err!=nil{return result,err};if err=json.Unmarshal(data,&cameras);err!=nil{return result,err}
  for _,c:=range cameras{if validCameraID(c.ID)&&c.Backend=="depthai"{result=append(result,c)}}
 }
 return result,nil
}

func captureCamera(c config,jobID,id string,count int, requestedMode ...string)(string,error){
 selectedMode:="";if len(requestedMode)>0{selectedMode=requestedMode[0]};if selectedMode!=""&&!validPipelineMode(selectedMode){return "",errors.New("invalid camera pipeline mode")};if !strings.HasPrefix(id,"depthai:")&&selectedMode!=""&&selectedMode!="rgb"{return "",errors.New("depth requires stereo hardware")}
 if !validCameraID(id)||count<1||count>30{return "",errors.New("invalid camera ID or frame count")}
 // Reuse a live session instead of tearing down a camera already in use.
 if !cameraLock.TryLock(){
  return captureSharedCamera(c,jobID,id,count,selectedMode)
 }
 defer cameraLock.Unlock()
 cameraView.Lock();cameraView.generation=0;cameraView.mode="recording";cameraView.id=id;cameraView.frame=nil;cameraView.lensPosition=nil;cameraView.whiteBalance=nil;cameraView.frameAt=time.Time{};cameraView.frameExpires=time.Time{};cameraView.Unlock()
 defer func(){cameraView.Lock();cameraView.mode="";cameraView.frame=nil;cameraView.lensPosition=nil;cameraView.whiteBalance=nil;cameraView.Unlock()}()
 // Confirm the selected ID is currently attached; no arbitrary paths/URLs.
 cameras,err:=discoverCameras()
 if err!=nil{return "",err}
 found:=false
 for _,cam:=range cameras{if cam.ID==id{found=true;break}}
 if !found{return "",errors.New("selected camera is not available")};cameraDiscoveryCache.Lock();cameraDiscoveryCache.cameras=cameras;cameraDiscoveryCache.at=time.Now();cameraDiscoveryCache.Unlock()
 dir,err:=os.MkdirTemp(dataDir,"camera-")
 if err!=nil{return "",err}
 defer os.RemoveAll(dir)
 ctx,cancel:=context.WithTimeout(context.Background(),time.Duration(45+count*3)*time.Second)
 defer cancel()
 started:=time.Now().UTC()
 stopFrames:=make(chan struct{});framesDone:=make(chan struct{})
 go func(){defer close(framesDone);ticker:=time.NewTicker(200*time.Millisecond);defer ticker.Stop();for{select{case <-stopFrames:return;case <-ticker.C:for i:=count-1;i>=0;i--{b,e:=os.ReadFile(filepath.Join(dir,fmt.Sprintf("frame-%02d.jpg",i)));if e==nil&&len(b)>4&&len(b)<4*1024*1024&&b[0]==255&&b[1]==216&&b[len(b)-2]==255&&b[len(b)-1]==217{cameraView.Lock();if cameraView.generation!=uint64(i+1){cameraView.frame=b;cameraView.frameAt=time.Now();cameraView.generation=uint64(i+1)};cameraView.Unlock();break}}}}}()
 defer func(){close(stopFrames);<-framesDone}()
 var metadata []byte
 var diagnostic captureLogTail
 if strings.HasPrefix(id,"depthai:"){
  saved,e:=readCameraSettings(id);if e!=nil{return "",e};if selectedMode!=""{saved.PipelineMode=selectedMode};raw,e:=json.Marshal(saved);if e!=nil{return "",e};settings:=string(raw)
  cmd:=cameraCommand(ctx,cameraPython,"-I","-c",depthaiCameraScript,"capture",strings.TrimPrefix(id,"depthai:"),dir,fmt.Sprint(count),settings);cmd.Stderr=&diagnostic
  metadata,err=cmd.Output()
 }else{
  node:="/dev/"+strings.TrimPrefix(id,"uvc:")
  // The output path is private and fixed; input is a discovered local UVC node.
  cmd:=cameraCommand(ctx,cameraFFmpeg,"-nostdin","-hide_banner","-loglevel","error","-f","v4l2","-i",node,"-vf","fps=1,scale=1280:720:force_original_aspect_ratio=decrease","-frames:v",fmt.Sprint(count),"-start_number","0","-q:v","3",filepath.Join(dir,"frame-%02d.jpg"));cmd.Stderr=&diagnostic
  err=cmd.Run()
 }
 if err!=nil{return "",cameraProcessError(ctx,"camera capture failed ("+strings.SplitN(id,":",2)[0]+", mode "+selectedMode+")",err,&diagnostic)}
 for i:=0;i<count;i++{
  name:=fmt.Sprintf("frame-%02d.jpg",i)
  path:=filepath.Join(dir,name)
  info,err:=os.Stat(path)
  if err!=nil{return "",err}
  if info.Size()<4||info.Size()>4*1024*1024{return "",errors.New("invalid camera frame size")}
  data,err:=os.ReadFile(path)
  if err!=nil{return "",err}
  if data[0]!=0xff||data[1]!=0xd8||data[len(data)-2]!=0xff||data[len(data)-1]!=0xd9{return "",errors.New("invalid JPEG frame")}
  cameraView.Lock();cameraView.frame=data;cameraView.Unlock()
  if err=uploadFabricAsset(c,jobID,name,"image/jpeg",data);err!=nil{return "",err}
  depthName:=fmt.Sprintf("depth-%02d.png",i);if d,e:=os.ReadFile(filepath.Join(dir,depthName));e==nil{if len(d)>4*1024*1024{return "",errors.New("depth frame too large")};if e=uploadFabricAsset(c,jobID,depthName,"image/png",d);e!=nil{return "",e}}else if !os.IsNotExist(e){return "",e}
 }
 report:=map[string]any{"camera_id":id,"frame_count":count,"started_at":started,"finished_at":time.Now().UTC()}
 if len(metadata)>0{raw,e:=cameraResult(metadata);if e!=nil{return "",e};report["backend_metadata"]=json.RawMessage(raw)}
 payload,err:=json.Marshal(report)
 if err!=nil{return "",err}
 if err=uploadFabricAsset(c,jobID,"camera-report.json","application/json",payload);err!=nil{return "",err}
 return fmt.Sprintf("Captured %d JPEG frame(s)",count),nil
}

func captureSharedCamera(c config,jobID,id string,count int,requestedMode ...string)(string,error){
 cameraView.Lock();if cameraView.mode==""||cameraView.id!=id{cameraView.Unlock();return "",errors.New("Camera busy or existing session ended; retry capture")};cameraView.captureConsumers++;cameraView.Unlock()
 defer func(){cameraView.Lock();cameraView.captureConsumers--;cancelUnusedPreviewLocked(time.Now());cameraView.Unlock()}()
 started:=time.Now().UTC()
 var last time.Time
 var lens,wb,exposure,iso *int
 var pipelineMode string
 for i:=0;i<count;i++{
  deadline:=time.Now().Add(15*time.Second)
  var frame,depth []byte
  for time.Now().Before(deadline){
   cameraView.Lock()
   active:=cameraView.mode!=""&&cameraView.id==id
   if active&&time.Since(cameraView.frameAt)<time.Second&&cameraView.frameAt.After(last)&&len(cameraView.frame)>4{
    frame=append([]byte(nil),cameraView.frame...);last=cameraView.frameAt;lens=cameraView.lensPosition;wb=cameraView.whiteBalance;exposure=cameraView.exposure;iso=cameraView.iso;pipelineMode=cameraView.pipelineMode;depth=append([]byte(nil),cameraView.depth...)
   }
   cameraView.Unlock()
   if len(frame)>0{break}
   if !active{return "",errors.New("Camera busy or existing session ended; retry capture")}
   time.Sleep(100*time.Millisecond)
  }
  if len(frame)==0{return "",errors.New("Timed out waiting for fresh camera frame")}
  if len(requestedMode)>0&&requestedMode[0]!=""&&requestedMode[0]!=pipelineMode{return "",errors.New("Active camera session uses a different pipeline mode; stop preview first")}
  if e:=uploadFabricAsset(c,jobID,fmt.Sprintf("frame-%02d.jpg",i),"image/jpeg",frame);e!=nil{return "",e}
  if pipelineMode=="depth"||pipelineMode=="rgb_depth"{if len(depth)==0{return "",errors.New("Depth frame unavailable in active session")};if e:=uploadFabricAsset(c,jobID,fmt.Sprintf("depth-%02d.png",i),"image/png",depth);e!=nil{return "",e}}
  if i+1<count{time.Sleep(time.Second)}
 }
 report:=map[string]any{"camera_id":id,"frame_count":count,"started_at":started,"finished_at":time.Now().UTC(),"source":"shared_session","pipeline_mode":pipelineMode,"depth_units":"mm","backend_metadata":map[string]any{"lens_position":lens,"white_balance_k":wb,"exposure_us":exposure,"iso":iso}}
 payload,e:=json.Marshal(report);if e!=nil{return "",e};if e=uploadFabricAsset(c,jobID,"camera-report.json","application/json",payload);e!=nil{return "",e}
 return fmt.Sprintf("Captured %d JPEG frame(s) from existing session",count),nil
}
func reportCameras(c config,jobID string)(string,error){
 var cameras []cameraInfo
 if cameraLock.TryLock(){
  var err error;cameras,err=discoverCameras();cameraLock.Unlock();if err!=nil{return "",err}
 }else{
  cameraDiscoveryCache.Lock();cameras=append([]cameraInfo(nil),cameraDiscoveryCache.cameras...);cameraDiscoveryCache.Unlock()
  if len(cameras)==0{return "",errors.New("Camera busy; no cached discovery available")}
 }
 data,err:=json.Marshal(cameras)
 if err!=nil{return "",err}
 if err=uploadFabricAsset(c,jobID,"cameras.json","application/json",data);err!=nil{return "",err}
 return fmt.Sprintf("Discovered %d camera node(s)",len(cameras)),nil
}
