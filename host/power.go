package main

import("context";"encoding/binary";"encoding/json";"errors";"fmt";"os";"os/exec";"path/filepath";"strconv";"strings";"sync";"time")

const powerBootConfig="/boot/firmware/config.txt"
const powerOverride="# BEGIN MainCreate USB power\n[all]\nusb_max_current_enable=1\n# END MainCreate USB power\n"
var powerMu sync.Mutex

func powerTreeInt(name string)*uint32{
 b,e:=os.ReadFile("/proc/device-tree/chosen/power/"+name);if e!=nil||len(b)!=4{return nil};v:=binary.BigEndian.Uint32(b);return &v
}
func powerCommand(args ...string)string{
 ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel()
 b,e:=exec.CommandContext(ctx,"/usr/bin/vcgencmd",args...).Output();if e!=nil||len(b)>2048{return ""};return strings.TrimSpace(string(b))
}
func readPowerConfig()(string,error){
 st,e:=os.Lstat(powerBootConfig);if e!=nil{return "",e};if !st.Mode().IsRegular()||st.Size()>256*1024{return "",errors.New("Unsupported boot config file")}
 b,e:=os.ReadFile(powerBootConfig);return string(b),e
}
func powerConfigState(raw string)(string,error){
 if strings.Count(raw,"# BEGIN MainCreate USB power")!=strings.Count(raw,powerOverride)||strings.Count(raw,"# END MainCreate USB power")!=strings.Count(raw,powerOverride)||strings.Count(raw,powerOverride)>1{return "",errors.New("Malformed managed power block")}
 if strings.Contains(raw,powerOverride)&&!strings.HasSuffix(raw,powerOverride){return "",errors.New("Managed power block is no longer last; review boot config locally")}
 if strings.HasSuffix(raw,powerOverride){return "high",nil};return "unmanaged",nil
}
func powerConfigEdit(raw,mode string)(string,error){
 state,e:=powerConfigState(raw);if e!=nil{return "",e}
 switch mode{case "high":
  if state=="high"{return raw,nil}
  if raw!=""&&!strings.HasSuffix(raw,"\n"){raw+="\n"}
  return raw+powerOverride,nil
 case "auto":
  if state=="high"{return strings.TrimSuffix(raw,powerOverride),nil};return raw,nil
 default:return "",errors.New("Unsupported USB current mode")}
}
func writePowerConfig(old,next string)error{
 if old==next{return nil}
 current,e:=readPowerConfig();if e!=nil{return e};if current!=old{return errors.New("Boot config changed; retry after review")}
 // Keep a backup in the service's private state, then atomically replace the boot file.
 if e=os.WriteFile(filepath.Join(dataDir,"power-config-before-change.txt"),[]byte(old),0600);e!=nil{return e}
 st,e:=os.Stat(powerBootConfig);if e!=nil{return e}
 temp,e:=os.CreateTemp(filepath.Dir(powerBootConfig),".maincreate-power-");if e!=nil{return e}
 defer os.Remove(temp.Name());defer temp.Close()
 if e=temp.Chmod(st.Mode().Perm());e!=nil{return e};if _,e=temp.WriteString(next);e!=nil{return e};if e=temp.Sync();e!=nil{return e};if e=temp.Close();e!=nil{return e}
 current,e=readPowerConfig();if e!=nil||current!=old{return errors.New("Boot config changed; refusing overwrite")}
 return os.Rename(temp.Name(),powerBootConfig)
}
func powerStatus()map[string]any{
 model:=strings.TrimRight(readSmallFile("/proc/device-tree/model"),"\x00")
 supported:=strings.HasPrefix(model,"Raspberry Pi 5 Model")
 out:=map[string]any{"model":model,"supported":supported,"observed_at":time.Now().UTC()}
 if !supported{return out}
 max:=powerTreeInt("max_current");bootHigh:=powerTreeInt("usb_max_current_enable")
 out["firmware_reported_supply_ma"]=max;out["boot_usb_high_current"]=bootHigh;out["boot_usb_over_current_detected"]=powerTreeInt("usb_over_current_detected");out["power_reset_flags"]=powerTreeInt("power_reset")
 active:=powerCommand("get_config","usb_max_current_enable");out["active_usb_current_config"]=active
 if v,e:=strconv.Atoi(strings.TrimPrefix(active,"usb_max_current_enable="));e==nil&&(v==0||v==1){limit:=600;if v==1{limit=1600};out["active_usb_limit_ma"]=limit}
 out["throttle_status"]=powerCommand("get_throttled")
 raw,e:=readPowerConfig();if e!=nil{out["boot_config_error"]=e.Error()}else{state,e:=powerConfigState(raw);if e!=nil{out["boot_config_error"]=e.Error()}else{out["managed_usb_override"]=state;out["boot_config_writable"]=os.Geteuid()==0;out["managed_override_needs_reboot"]=state=="high"&&active!="usb_max_current_enable=1"}}
 return out
}
func remoteHostPower(c config,j fabricJob,write bool)(string,error){
 powerMu.Lock();defer powerMu.Unlock()
 status:=powerStatus()
 if write{
  if status["supported"]!=true||os.Geteuid()!=0{return "",errors.New("Power changes require a managed Raspberry Pi 5 running as root")}
  mode:=j.Parameters.USBCurrentMode
  if mode!="auto"&&mode!="high"{return "",errors.New("USB current mode must be auto or high")}
  max:=powerTreeInt("max_current")
  if mode=="high"&&(max==nil||*max<5000)&&j.Parameters.SupplyConfirmed!="5v-5a-confirmed"{return "",errors.New("High USB current requires firmware-reported 5A supply or explicit operator confirmation of a suitable 5V 5A supply")}
  if mode=="high"&&powerCommand("get_throttled")!="throttled=0x0"{return "",errors.New("Cannot enable high USB current while power health is unknown or throttling flags are set")}
  raw,e:=readPowerConfig();if e!=nil{return "",e};next,e:=powerConfigEdit(raw,mode);if e!=nil{return "",e};if e=writePowerConfig(raw,next);e!=nil{return "",e}
  status=powerStatus();status["changed"]=raw!=next;status["reboot_required"]=raw!=next;status["requested_mode"]=mode;status["reboot_performed"]=false
 }
 b,e:=json.Marshal(status);if e!=nil{return "",e};if e=uploadFabricAsset(c,j.ID,"power-status.json","application/json",b);e!=nil{return "",e};return fmt.Sprintf("%s",b),nil
}
