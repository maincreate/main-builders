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
 packages:=[]string{"ffmpeg"};if backend=="depthai"{packages=[]string{"python3-venv"}}
 run:=func(path string,args ...string)error{cmd:=cameraCommand(ctx,path,args...);cmd.Env=append(cmd.Env,"DEBIAN_FRONTEND=noninteractive");return cmd.Run()}
 if err:=run("/usr/bin/apt-get","update");err!=nil{return "",fmt.Errorf("apt update: %w",err)}
 if err:=run("/usr/bin/apt-get",append([]string{"install","-y"},packages...)...);err!=nil{return "",fmt.Errorf("camera packages: %w",err)}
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
        except Exception:
            pass
        result.append(item)
    print(json.dumps(result))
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
            camera = pipeline.create(dai.node.Camera).build(dai.CameraBoardSocket.CAM_A)
            queue = camera.requestOutput((1280,720), type=dai.ImgFrame.Type.BGR888p, fps=10).createOutputQueue()
            control_queue = camera.inputControl.createInputQueue()
            pipeline.start()
            control = dai.CameraControl()
            apply_exposure(control, settings)
            supported=autofocus_supported(device)
            apply_focus(control,settings,supported)
            control_queue.send(control)
            for _ in range(30):
                queue.get()
            for i in range(count):
                packet = queue.get()
                frame = packet.getCvFrame()
                if not cv2.imwrite(directory+"/frame-%02d.jpg"%i, frame):
                    raise RuntimeError("Image write failed")
                if i+1 < count:
                    time.sleep(1)
            print(json.dumps({"usb_speed":str(device.getUsbSpeed()),"autofocus_supported":supported,"lens_position":packet.getLensPosition(),"settings":settings}))
`

func cameraCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
 cmd := exec.CommandContext(ctx,path,args...)
 cmd.Env=[]string{"PATH=/usr/bin:/bin","LANG=C.UTF-8","HOME=/var/lib/maincreate","PYTHONNOUSERSITE=1"}
 cmd.WaitDelay=2*time.Second
 return cmd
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
  result=append(result,cameraInfo{ID:id,Backend:"uvc",Name:strings.TrimSpace(string(name))})
 }
 if _,err:=os.Stat(cameraPython);err==nil {
  ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second)
  defer cancel()
  data,err:=cameraCommand(ctx,cameraPython,"-I","-c",depthaiCameraScript,"discover").Output()
  if err!=nil{return result,fmt.Errorf("DepthAI discovery failed: %w",err)}
  var cameras []cameraInfo
  if err=json.Unmarshal(data,&cameras);err!=nil{return result,err}
  for _,c:=range cameras{if validCameraID(c.ID)&&c.Backend=="depthai"{result=append(result,c)}}
 }
 return result,nil
}

func captureCamera(c config,jobID,id string,count int)(string,error){
 if !validCameraID(id)||count<1||count>30{return "",errors.New("invalid camera ID or frame count")}
 // Recording takes precedence over a browser preview.
 cameraView.Lock();if cameraView.mode=="preview"&&cameraView.cancel!=nil{cameraView.cancel()};cameraView.Unlock()
 cameraLock.Lock();defer cameraLock.Unlock()
 cameraView.Lock();cameraView.mode="recording";cameraView.id=id;cameraView.frame=nil;cameraView.frameExpires=time.Time{};cameraView.Unlock()
 defer func(){cameraView.Lock();cameraView.mode="";cameraView.Unlock()}()
 // Confirm the selected ID is currently attached; no arbitrary paths/URLs.
 cameras,err:=discoverCameras()
 if err!=nil{return "",err}
 found:=false
 for _,cam:=range cameras{if cam.ID==id{found=true;break}}
 if !found{return "",errors.New("selected camera is not available")}
 dir,err:=os.MkdirTemp(dataDir,"camera-")
 if err!=nil{return "",err}
 defer os.RemoveAll(dir)
 ctx,cancel:=context.WithTimeout(context.Background(),time.Duration(45+count*3)*time.Second)
 defer cancel()
 started:=time.Now().UTC()
 stopFrames:=make(chan struct{});framesDone:=make(chan struct{})
 go func(){defer close(framesDone);ticker:=time.NewTicker(200*time.Millisecond);defer ticker.Stop();for{select{case <-stopFrames:return;case <-ticker.C:for i:=count-1;i>=0;i--{b,e:=os.ReadFile(filepath.Join(dir,fmt.Sprintf("frame-%02d.jpg",i)));if e==nil&&len(b)>4&&len(b)<4*1024*1024&&b[0]==255&&b[1]==216&&b[len(b)-2]==255&&b[len(b)-1]==217{cameraView.Lock();cameraView.frame=b;cameraView.Unlock();break}}}}}()
 defer func(){close(stopFrames);<-framesDone}()
 var metadata []byte
 if strings.HasPrefix(id,"depthai:"){
  settings,e:=cameraSettingsJSON(id);if e!=nil{return "",e}
  metadata,err=cameraCommand(ctx,cameraPython,"-I","-c",depthaiCameraScript,"capture",strings.TrimPrefix(id,"depthai:"),dir,fmt.Sprint(count),settings).Output()
 }else{
  node:="/dev/"+strings.TrimPrefix(id,"uvc:")
  // The output path is private and fixed; input is a discovered local UVC node.
  err=cameraCommand(ctx,cameraFFmpeg,"-nostdin","-hide_banner","-loglevel","error","-f","v4l2","-i",node,"-vf","fps=1,scale=1280:720:force_original_aspect_ratio=decrease","-frames:v",fmt.Sprint(count),"-start_number","0","-q:v","3",filepath.Join(dir,"frame-%02d.jpg")).Run()
 }
 if err!=nil{return "",fmt.Errorf("camera capture failed: %w",err)}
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
 }
 report:=map[string]any{"camera_id":id,"frame_count":count,"started_at":started,"finished_at":time.Now().UTC()}
 if json.Valid(metadata){report["backend_metadata"]=json.RawMessage(metadata)}
 payload,err:=json.Marshal(report)
 if err!=nil{return "",err}
 if err=uploadFabricAsset(c,jobID,"camera-report.json","application/json",payload);err!=nil{return "",err}
 return fmt.Sprintf("Captured %d JPEG frame(s)",count),nil
}

func reportCameras(c config,jobID string)(string,error){
 cameras,err:=discoverCameras()
 if err!=nil{return "",err}
 data,err:=json.Marshal(cameras)
 if err!=nil{return "",err}
 if err=uploadFabricAsset(c,jobID,"cameras.json","application/json",data);err!=nil{return "",err}
 return fmt.Sprintf("Discovered %d camera node(s)",len(cameras)),nil
}
