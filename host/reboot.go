package main

// A reboot is a typed, single-host Fabric operation. Completion is acknowledged
// only by the enrolled service after observing a different Linux boot ID.
import (
 "context"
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

type rebootMarker struct {
 JobID string `json:"job_id"`
 BootID string `json:"boot_id"`
 RunnerUnit string `json:"runner_unit,omitempty"`
}
var rebootBootPattern=regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var rebootJobPattern=regexp.MustCompile("^[a-f0-9]{32}$")
var rebootUnitPattern=regexp.MustCompile("^actions[.]runner[.][A-Za-z0-9_.-]+[.]service$")
func currentBootID()(string,error){
 b,e:=os.ReadFile("/proc/sys/kernel/random/boot_id");if e!=nil{return "",e}
 id:=strings.TrimSpace(string(b));if !rebootBootPattern.MatchString(id){return "",errors.New("Invalid Linux boot ID")};return id,nil
}
func rebootMarkerPath()string{return filepath.Join(dataDir,"pending-reboot.json")}
func validRebootMarker(m rebootMarker)bool{
 return rebootJobPattern.MatchString(m.JobID)&&rebootBootPattern.MatchString(m.BootID)&&(m.RunnerUnit==""||rebootUnitPattern.MatchString(m.RunnerUnit))
}
func saveRebootMarker(m rebootMarker)error{
 if !validRebootMarker(m){return errors.New("Invalid reboot marker")}
 b,e:=json.Marshal(m);if e!=nil{return e}
 path:=rebootMarkerPath();f,e:=os.OpenFile(path+".tmp",os.O_WRONLY|os.O_CREATE|os.O_TRUNC,0600);if e!=nil{return e}
 _,e=f.Write(b);if e==nil{e=f.Sync()};closeErr:=f.Close();if e==nil{e=closeErr};if e!=nil{return e}
 if e=os.Rename(path+".tmp",path);e!=nil{return e}
 d,e:=os.Open(dataDir);if e!=nil{return e};defer d.Close();return d.Sync()
}
func rebootSystemctl(args ...string)(string,error){
 ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel()
 b,e:=exec.CommandContext(ctx,"/usr/bin/systemctl",args...).CombinedOutput()
 if len(b)>1000{b=b[len(b)-1000:]}
 if e!=nil{return "",fmt.Errorf("systemctl %s: %w: %s",args[0],e,strings.TrimSpace(string(b)))}
 return strings.TrimSpace(string(b)),nil
}
func rebootRunnerUnit()(string,error){
 b,e:=os.ReadFile(filepath.Join(runnerDir,".service"))
 if errors.Is(e,os.ErrNotExist){
  if _,err:=os.Stat(filepath.Join(runnerDir,".runner"));!errors.Is(err,os.ErrNotExist){return "",errors.New("Managed runner registration exists without a service; cannot prove idle")}
  return "",nil
 }
 if e!=nil{return "",e}
 unit:=strings.TrimSpace(string(b));if !rebootUnitPattern.MatchString(unit){return "",errors.New("Invalid managed runner service")}
 state,e:=rebootSystemctl("show","--property=ActiveState","--value",unit);if e!=nil{return "",e}
 switch state{case "active":return unit,nil;case "inactive":return "",nil;default:return "",fmt.Errorf("Managed runner is not stable: %s",state)}
}
func thawRebootRunner(unit string)error{
 if unit==""{return nil}
 state,e:=rebootSystemctl("show","--property=FreezerState","--value",unit);if e!=nil{return e}
 // Older systemd versions may expose no freezer state. Freeze could not have
 // succeeded on those systems. No thaw is necessary for an unfrozen unit.
 if state==""||state=="running"{return nil}
 _,e=rebootSystemctl("thaw",unit);return e
}
func rebootWorkerActive()(bool,error){
 entries,e:=os.ReadDir("/proc");if e!=nil{return false,e}
 for _,entry:=range entries{
  if !entry.IsDir(){continue};pid:=entry.Name();if pid==""||strings.Trim(pid,"0123456789")!=""{continue}
  b,e:=os.ReadFile(filepath.Join("/proc",pid,"comm"))
  if errors.Is(e,os.ErrNotExist){continue};if e!=nil{return false,e}
  if strings.TrimSpace(string(b))=="Runner.Worker"{return true,nil}
 }
 return false,nil
}
func reportReboot(c config,id string,ok bool,message string,proof ...string)error{
 status:="failed";if ok{status="completed"}
 payload:=map[string]any{"id":c.ID,"job_id":id,"success":ok,"logs":message,
  "steps":[]map[string]string{{"capability":"host.reboot","status":status}}}
 if ok&&len(proof)==2{payload["reboot_proof"]=map[string]string{"before":proof[0],"after":proof[1]}}
 return post(c.Controller,"/api/agent/jobs/complete",c.Token,payload,nil)
}
func rebootOutcome(before,after string)(bool,string){
 if !rebootBootPattern.MatchString(before)||!rebootBootPattern.MatchString(after){return false,"Invalid boot identity; reboot not verified"}
 if before==after{return false,"Host Service returned without a new Linux boot ID; reboot not verified"}
 return true,"Reboot verified: Linux boot ID changed from "+before+" to "+after+"; Host Service reconnected"
}
// Retain the marker on transport failure, retrying only the acknowledgement,
// never the reboot. A same-boot service restart thaws any frozen idle runner.
func recoverPendingReboot(c config)(bool,error){
 b,e:=os.ReadFile(rebootMarkerPath());if errors.Is(e,os.ErrNotExist){return false,nil};if e!=nil{return true,e}
 var m rebootMarker;if e=json.Unmarshal(b,&m);e!=nil||!validRebootMarker(m){return true,errors.New("Invalid pending reboot marker; operator review required")}
 after,e:=currentBootID();if e!=nil{return true,e}
 ok,message:=rebootOutcome(m.BootID,after)
 if !ok&&m.RunnerUnit!=""{
  if e=thawRebootRunner(m.RunnerUnit);e!=nil{return true,e}
 }
 if e=reportReboot(c,m.JobID,ok,message,m.BootID,after);e!=nil{return true,e}
 return false,os.Remove(rebootMarkerPath())
}
func executeRebootJob(c config,job fabricJob)error{
 fail:=func(e error)error{return reportReboot(c,job.ID,false,e.Error())}
 if os.Geteuid()!=0{return fail(errors.New("Reboot requires the managed root Host Service"))}
 if !cameraLock.TryLock(){return fail(errors.New("Camera session active; finish recording or stop preview before reboot"))}
 defer cameraLock.Unlock()
 recorder.Lock();recording:=recorder.Current!=nil&&recorder.Current.End.IsZero();recorder.Unlock()
 if recording{return fail(errors.New("Camera recording active; stop it before reboot"))}
 busy,e:=rebootWorkerActive();if e!=nil{return fail(e)};if busy{return fail(errors.New("GitHub build active; retry after it drains"))}
 boot,e:=currentBootID();if e!=nil{return fail(e)}
 unit,e:=rebootRunnerUnit();if e!=nil{return fail(e)}
 m:=rebootMarker{JobID:job.ID,BootID:boot,RunnerUnit:unit}
 if e=saveRebootMarker(m);e!=nil{return fail(e)}
 // Freeze the idle runner before rechecking worker activity. This closes
 // the local scheduling window without cancelling an active build.
 finishFailure:=func(cause error)error{
  if err:=thawRebootRunner(unit);err!=nil{return fmt.Errorf("%v; thaw pending: %w",cause,err)}
  if err:=fail(cause);err!=nil{return err};return os.Remove(rebootMarkerPath())
 }
 if unit!=""{
  if _,e=rebootSystemctl("freeze",unit);e!=nil{return finishFailure(e)}
  state,err:=rebootSystemctl("show","--property=FreezerState","--value",unit)
  if err!=nil{return finishFailure(err)};if state!="frozen"{return finishFailure(errors.New("Runner drain could not be verified"))}
 }
 busy,e=rebootWorkerActive();if e!=nil{return finishFailure(e)};if busy{return finishFailure(errors.New("GitHub build became active; runner thawed; retry after it drains"))}
 // Request a normal systemd shutdown, not a forced reboot. Leave the job
 // running and the marker intact until the next boot acknowledges it.
 if _,e=rebootSystemctl("--no-block","reboot");e!=nil{return finishFailure(e)}
 time.Sleep(60*time.Second)
 return finishFailure(errors.New("Reboot request did not stop the Host Service within 60 seconds"))
}
