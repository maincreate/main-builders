package main
import("context";"encoding/json";"errors";"fmt";"os";"os/exec";"path/filepath";"strings";"time")
// DepthAI v3 has its own reconnect timeout (10s); allow additional time
// for disconnect detection, USB rediscovery and pipeline restart.
func cameraWatchdogLimits(depth bool)(time.Duration,time.Duration){if depth{return 45*time.Second,20*time.Second};return 20*time.Second,5*time.Second}
func isCameraLinkError(e error)bool{if e==nil{return false};s:=strings.ToLower(e.Error());for _,v:=range []string{"x_link","communication exception","camera unavailable","watchdog","reconnect","stalled","first-frame timeout","closed connection","no device"}{if strings.Contains(s,v){return true}};return false}
func cameraRateReady(target,requested,effective int,measured float64,frame,now time.Time)bool{
 if frame.IsZero()||now.Sub(frame)>time.Second{return false}
 if target==0{return true}
 return requested==target&&effective==target&&measured>=float64(target)*0.95&&measured<=float64(target)*1.10
}
type cameraHostDiagnostic struct{
 At time.Time `json:"at"`
 USB []map[string]string `json:"usb_devices,omitempty"`
 Kernel []string `json:"kernel_events,omitempty"`
 KernelError string `json:"kernel_error,omitempty"`
 PiThrottle string `json:"pi_throttle,omitempty"`
}
func readSmallFile(path string)string{b,e:=os.ReadFile(path);if e!=nil||len(b)>1024{return ""};return strings.TrimSpace(string(b))}
func collectCameraHostDiagnostic(id string)cameraHostDiagnostic{
 d:=cameraHostDiagnostic{At:time.Now().UTC()}
 entries,_:=filepath.Glob("/sys/bus/usb/devices/*")
 for _,p:=range entries{
  vendor:=readSmallFile(filepath.Join(p,"idVendor"));if vendor!="03e7"{continue}
  item:=map[string]string{"path":filepath.Base(p),"idVendor":vendor}
  for _,field:=range []string{"idProduct","speed","busnum","devnum","bMaxPower","power/control","power/runtime_status","power/autosuspend_delay_ms"}{if v:=readSmallFile(filepath.Join(p,field));v!=""{item[field]=v}}
  d.USB=append(d.USB,item);if len(d.USB)>=8{break}
 }
 ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
 // Fixed read-only command, never arbitrary log queries or commands.
 var tail captureLogTail
 cmd:=exec.CommandContext(ctx,"/usr/bin/journalctl","-k","--since=-2min","-n","200","--no-pager","-o","short-iso")
 raw,e:=cmd.Output();if e!=nil{d.KernelError=e.Error()}else{
  for _,line:=range strings.Split(string(raw),"\n"){low:=strings.ToLower(line);if strings.Contains(low,"usb ")||strings.Contains(low,"xhci")||strings.Contains(low,"under-voltage")||strings.Contains(low,"undervoltage")||strings.Contains(low,"over-current")||strings.Contains(low,"overcurrent")||strings.Contains(low,"throttl"){if len(line)>512{line=line[:512]};_,_=tail.Write([]byte(line+"\n"))}}
  if t:=tail.text();t!=""{d.Kernel=strings.Split(t,"\n")}
 }
 powerCtx,powerCancel:=context.WithTimeout(context.Background(),time.Second);defer powerCancel()
 if b,e:=exec.CommandContext(powerCtx,"/usr/bin/vcgencmd","get_throttled").Output();e==nil&&len(b)<128{d.PiThrottle=strings.TrimSpace(string(b))}
 return d
}
func cameraArmFailure(c config,jobID,id,message string)(string,error){
 diag:=collectCameraHostDiagnostic(id)
 cameraView.Lock();report:=map[string]any{"error":message,"requested_fps":cameraView.requestedFPS,"effective_fps":cameraView.effectiveFPS,"capture_fps":cameraView.captureFPS,"capture_metrics":cameraView.metrics.snapshot(),"last_host_diagnostic":cameraView.diagnostic,"host_diagnostic":diag,"preview_error":cameraView.previewError};cameraView.Unlock()
 raw,e:=json.Marshal(report);if e==nil{if e=uploadFabricAsset(c,jobID,"camera-arm-diagnostics.json","application/json",raw);e!=nil{return "",fmt.Errorf("%s (diagnostic upload failed: %v)",message,e)}}
 return "",errors.New(message)
}
