package main
import("encoding/json";"errors";"net/http";"os";"path/filepath";"strings";"sync";"strconv")
type cameraSettings struct{PreviewFPS int `json:"preview_fps"`;PipelineMode string `json:"pipeline_mode"`;Mode string `json:"mode"`;Exposure int `json:"exposure_us"`;ISO int `json:"iso"`;Compensation int `json:"compensation"`;Focus *int `json:"focus,omitempty"`;Autofocus int64 `json:"autofocus,omitempty"`;WhiteBalance *int `json:"white_balance_k,omitempty"`}
var cameraSettingsMu sync.Mutex
func defaultCameraSettings()cameraSettings{return cameraSettings{PreviewFPS:5,PipelineMode:"rgb",Mode:"auto",Exposure:2500,ISO:100}}
func validPipelineMode(m string)bool{return m=="rgb"||m=="depth"||m=="rgb_depth"}
// Conservative preview policy, not a claim about sensor maximum FPS. Combined RGB/depth has the largest host transfer cost.
func previewRates(mode string)[]int{if mode=="rgb_depth"{return []int{5,10,15}};return []int{5,10,15,20,25,30}}
func validPreviewFPS(mode string,fps int)bool{if fps==0{return true};for _,v:=range previewRates(mode){if fps==v{return true}};return false}
func validCameraSettings(s cameraSettings)bool{return validPreviewFPS(s.PipelineMode,s.PreviewFPS)&&validPipelineMode(s.PipelineMode)&& (s.Mode=="auto"||s.Mode=="manual")&&s.Exposure>=100&&s.Exposure<=33000&&s.ISO>=100&&s.ISO<=1600&&s.Compensation>=-9&&s.Compensation<=9&&(s.Focus==nil||(*s.Focus>=0&&*s.Focus<=255))&&s.Autofocus>=0&&(s.WhiteBalance==nil||(*s.WhiteBalance>=1000&&*s.WhiteBalance<=12000))}
func cameraSettingsPath(id string)string{return filepath.Join(dataDir,"camera-settings-"+strings.ReplaceAll(id,":","-")+".json")}
func readCameraSettings(id string)(cameraSettings,error){
 s:=defaultCameraSettings();if !validCameraID(id)||!strings.HasPrefix(id,"depthai:"){return s,errors.New("Exposure controls currently support DepthAI cameras only")}
 cameraSettingsMu.Lock();defer cameraSettingsMu.Unlock()
 b,e:=os.ReadFile(cameraSettingsPath(id));if os.IsNotExist(e){return s,nil};if e!=nil{return s,e};if e=json.Unmarshal(b,&s);e!=nil||!validCameraSettings(s){return defaultCameraSettings(),errors.New("Invalid saved camera settings")};return s,nil
}
func writeCameraSettings(id string,s cameraSettings)error{
 if !validCameraID(id)||!strings.HasPrefix(id,"depthai:")||!validCameraSettings(s){return errors.New("Invalid or unsupported camera settings")}
 cameraSettingsMu.Lock();defer cameraSettingsMu.Unlock()
 b,e:=json.Marshal(s);if e!=nil{return e};p:=cameraSettingsPath(id);if e=os.WriteFile(p+".tmp",b,0600);e!=nil{return e};return os.Rename(p+".tmp",p)
}
func cameraSettingsJSON(id string)(string,error){s,e:=readCameraSettings(id);if e!=nil{return "",e};b,e:=json.Marshal(s);return string(b),e}
func dashCameraSettings(w http.ResponseWriter,r *http.Request){
 id:=r.URL.Query().Get("id")
 if r.Method=="POST"{if r.Header.Get("X-MainCreate-Preview")!="1"{http.Error(w,"Invalid request",403);return};s,_:=readCameraSettings(id);r.Body=http.MaxBytesReader(w,r.Body,2048);d:=json.NewDecoder(r.Body);d.DisallowUnknownFields();if e:=d.Decode(&s);e!=nil||!validCameraSettings(s){http.Error(w,"Invalid settings",400);return};if e:=writeCameraSettings(id,s);e!=nil{http.Error(w,e.Error(),400);return}
 }else if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 s,e:=readCameraSettings(id);if e!=nil{http.Error(w,e.Error(),400);return};if s.PreviewFPS==0{s.PreviewFPS=5};dashJSON(w,map[string]any{"pipeline_mode":s.PipelineMode,"preview_fps":s.PreviewFPS,"preview_rates":previewRates(s.PipelineMode),"mode":s.Mode,"exposure_us":s.Exposure,"iso":s.ISO,"compensation":s.Compensation,"focus":s.Focus,"autofocus":s.Autofocus,"white_balance_k":s.WhiteBalance})
}
func remoteCameraSettings(c config,j fabricJob,write bool)(string,error){
 id:=j.Parameters.CameraID
 if write{exp,e:=strconv.Atoi(j.Parameters.Exposure);if e!=nil{return "",e};iso,e:=strconv.Atoi(j.Parameters.ISO);if e!=nil{return "",e};comp,e:=strconv.Atoi(j.Parameters.Compensation);if e!=nil{return "",e};s,e:=readCameraSettings(id);if e!=nil{return "",e};s.Mode=j.Parameters.Mode;s.Exposure=exp;s.ISO=iso;s.Compensation=comp;if e=writeCameraSettings(id,s);e!=nil{return "",e}}
 s,e:=cameraSettingsJSON(id);if e!=nil{return "",e};if e=uploadFabricAsset(c,j.ID,"camera-settings.json","application/json",[]byte(s));e!=nil{return "",e};return s,nil
}
const depthaiExposureScript=`
def autofocus_supported(device):
    return any(c.socket == dai.CameraBoardSocket.CAM_A and c.hasAutofocus for c in device.getConnectedCameraFeatures())
def apply_focus(control, settings, supported):
    if not supported: return
    if settings.get("focus") is not None:
        control.setAutoFocusMode(dai.CameraControl.AutoFocusMode.OFF)
        control.setManualFocus(settings["focus"])
    else:
        control.setAutoFocusMode(dai.CameraControl.AutoFocusMode.CONTINUOUS_VIDEO)
def apply_white_balance(control, settings):
    if settings.get("white_balance_k") is not None:
        control.setAutoWhiteBalanceMode(dai.CameraControl.AutoWhiteBalanceMode.OFF)
        control.setManualWhiteBalance(settings["white_balance_k"])
    else:
        control.setAutoWhiteBalanceMode(dai.CameraControl.AutoWhiteBalanceMode.AUTO)
def configure_pipeline(p, device, settings, fps, queue_size=1, queue_blocking=False):
    mode=settings.get("pipeline_mode","rgb")
    sockets={c.socket for c in device.getConnectedCameraFeatures()}
    supported=autofocus_supported(device)
    rgbq=depthq=controls=None
    if mode in ("rgb","rgb_depth"):
        camera=p.create(dai.node.Camera).build(dai.CameraBoardSocket.CAM_A)
        apply_exposure(camera.initialControl,settings)
        apply_focus(camera.initialControl,settings,supported)
        apply_white_balance(camera.initialControl,settings)
        rgbq=camera.requestOutput((1280,720),type=dai.ImgFrame.Type.BGR888p,fps=fps).createOutputQueue(maxSize=queue_size,blocking=queue_blocking)
        controls=camera.inputControl.createInputQueue()
    if mode in ("depth","rgb_depth"):
        if not {dai.CameraBoardSocket.CAM_B,dai.CameraBoardSocket.CAM_C}.issubset(sockets):
            raise RuntimeError("Stereo depth is unavailable on this camera")
        left=p.create(dai.node.Camera).build(dai.CameraBoardSocket.CAM_B)
        right=p.create(dai.node.Camera).build(dai.CameraBoardSocket.CAM_C)
        stereo=p.create(dai.node.StereoDepth)
        left.requestOutput((640,400),type=dai.ImgFrame.Type.GRAY8,fps=fps).link(stereo.left)
        right.requestOutput((640,400),type=dai.ImgFrame.Type.GRAY8,fps=fps).link(stereo.right)
        depthq=stereo.depth.createOutputQueue(maxSize=queue_size,blocking=queue_blocking)
    return rgbq,depthq,controls,supported
def camera_frame(rgbq,depthq,supported):
    import numpy as np
    depth=depthq.get().getFrame() if depthq is not None else None
    if rgbq is not None:
        packet=rgbq.get()
        return packet.getCvFrame(),depth,frame_metadata(packet,supported)
    preview=cv2.applyColorMap(np.clip(depth.astype(np.float32)*255/5000,0,255).astype(np.uint8),cv2.COLORMAP_TURBO)
    preview[depth==0]=0
    return preview,depth,{}
def frame_metadata(packet, supported):
    return {"lens_position":packet.getLensPosition() if supported else None,"white_balance_k":packet.getColorTemperature(),"exposure_us":int(packet.getExposureTime().total_seconds()*1000000+0.5),"iso":packet.getSensitivity()}
def apply_exposure(control, settings):
    if settings["mode"] == "manual":
        control.setManualExposure(settings["exposure_us"], settings["iso"])
    else:
        control.setAutoExposureEnable()
        control.setAutoExposureCompensation(settings["compensation"])
`
