package main

import(
 "errors"
 "os"
 "time"
)

// Automatic camera inclusion is best effort. An explicitly selected camera
// takes priority, then a running preview, then the discovered inventory.
func chooseDiagnosticCamera(requested,active string,cameras []cameraInfo)string{
 if requested!=""{return requested}
 if active!=""&&validCameraID(active){return active}
 for _,c:=range cameras{if validCameraID(c.ID){return c.ID}}
 return ""
}
func resolveDiagnosticCamera(requested string)(string,string){
 if requested!=""{return requested,""}
 cameraView.Lock();active:="";if cameraView.mode=="preview"&&cameraView.livePreview&&!cameraView.stopRequested{active=cameraView.id};cameraView.Unlock()
 if active!=""{return active,""}
 // Discovery can yield usable UVC cameras even if the DepthAI SDK fails.
 cameras,e:=discoverCameras()
 id:=chooseDiagnosticCamera("","",cameras)
 if id!=""{return id,""}
 if e!=nil{return "","camera discovery unavailable: "+e.Error()}
 return "","no camera connected; serial-only diagnostics"
}
func prepareDiagnosticCamera(id string,hasSerial bool)error{
 if _,e:=os.Stat(cameraFFmpeg);e!=nil{return errors.New("FFmpeg not installed")}
 cameraView.Lock();mode,activeID:=cameraView.mode,cameraView.id;cameraView.Unlock()
 if mode==""{if e:=startCameraPreview(id,"live");e!=nil{return e}}
 if mode!=""&&(mode!="preview"||activeID!=id){return errors.New("camera busy")}
 timeout:=75*time.Second
 // Do not hold the serial diagnostic workflow indefinitely for a failing
 // optional camera. A camera-only session still requires a working camera.
 if hasSerial{timeout=20*time.Second}
 for deadline:=time.Now().Add(timeout);time.Now().Before(deadline);{
  cameraView.Lock()
  ready:=cameraView.mode=="preview"&&cameraView.id==id&&cameraView.livePreview&&!cameraView.stopRequested&&len(cameraView.frame)>4&&time.Since(cameraView.frameAt)<2*time.Second
  idle:=cameraView.mode==""
  cameraView.Unlock()
  if ready{return nil};if idle{return errors.New("camera acquisition ended before recording")}
  time.Sleep(50*time.Millisecond)
 }
 return errors.New("camera not delivering fresh frames")
}
