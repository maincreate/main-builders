package main
import("encoding/json";"errors";"net/http";"os";"path/filepath";"strings";"sync";"strconv")
type cameraSettings struct{Mode string `json:"mode"`;Exposure int `json:"exposure_us"`;ISO int `json:"iso"`;Compensation int `json:"compensation"`}
var cameraSettingsMu sync.Mutex
func defaultCameraSettings()cameraSettings{return cameraSettings{"auto",2500,100,0}}
func validCameraSettings(s cameraSettings)bool{return (s.Mode=="auto"||s.Mode=="manual")&&s.Exposure>=100&&s.Exposure<=33000&&s.ISO>=100&&s.ISO<=1600&&s.Compensation>=-9&&s.Compensation<=9}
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
 if r.Method=="POST"{if r.Header.Get("X-MainCreate-Preview")!="1"{http.Error(w,"Invalid request",403);return};var s cameraSettings;r.Body=http.MaxBytesReader(w,r.Body,2048);d:=json.NewDecoder(r.Body);d.DisallowUnknownFields();if e:=d.Decode(&s);e!=nil||!validCameraSettings(s){http.Error(w,"Invalid settings",400);return};if e:=writeCameraSettings(id,s);e!=nil{http.Error(w,e.Error(),400);return}
 }else if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 s,e:=readCameraSettings(id);if e!=nil{http.Error(w,e.Error(),400);return};dashJSON(w,s)
}
func remoteCameraSettings(c config,j fabricJob,write bool)(string,error){
 id:=j.Parameters.CameraID
 if write{exp,e:=strconv.Atoi(j.Parameters.Exposure);if e!=nil{return "",e};iso,e:=strconv.Atoi(j.Parameters.ISO);if e!=nil{return "",e};comp,e:=strconv.Atoi(j.Parameters.Compensation);if e!=nil{return "",e};if e=writeCameraSettings(id,cameraSettings{j.Parameters.Mode,exp,iso,comp});e!=nil{return "",e}}
 s,e:=cameraSettingsJSON(id);if e!=nil{return "",e};if e=uploadFabricAsset(c,j.ID,"camera-settings.json","application/json",[]byte(s));e!=nil{return "",e};return s,nil
}
const depthaiExposureScript=`
def apply_exposure(control, settings):
    if settings["mode"] == "manual":
        control.setManualExposure(settings["exposure_us"], settings["iso"])
    else:
        control.setAutoExposureEnable()
        control.setAutoExposureCompensation(settings["compensation"])
`
