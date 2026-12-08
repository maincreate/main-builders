package main

// Guarded ESP32-S3 firmware writer. Never executes unless the controller has
// explicitly released an administrator-approved device-write job with validated
// backup and source evidence. Host repeats hardware checks before every write.
import (
 "context"
 "encoding/binary"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "regexp"
 "runtime"
 "strings"
 "time"
)

const flashBaud="460800"
const flashVersion="5.5.6"
var flashSecurityBootDisabled=regexp.MustCompile(`(?m)^Secure Boot: Disabled\s*$`)
var flashEncryptionDisabled=regexp.MustCompile(`(?m)^Flash Encryption: Disabled\s*$`)
var flashSecurityFlagsZero=regexp.MustCompile(`(?m)^Flags: 0x00000000\b`)

func flashSecurityAllowsPlaintext(raw string) error{
 if !flashSecurityBootDisabled.MatchString(raw)||!flashEncryptionDisabled.MatchString(raw)||
   !flashSecurityFlagsZero.MatchString(raw){
  return errors.New("security state unknown or incompatible with unencrypted ESP32-S3 flash")
 }
 return nil
}
func verifyFlashImageLayout(images map[string][]byte)error{
 if len(images)!=3{return errors.New("incomplete ESP32-S3 firmware image set")}
 for _,name:=range flashArtifactNames{
  image,exists:=images[name]
  if !exists||len(image)<1024||len(image)>flashSourceMaxBytes{
   return fmt.Errorf("missing or invalid firmware image: %s",name)
  }
 }
 // ESP-IDF 5.5.6 minimal ESP32-S3 project offsets. Reject any image that
 // overlaps the next section or exceeds the observed 16MB flash capacity.
 if len(images["esp32s3-bootloader.bin"])>0x8000||
  len(images["esp32s3-partitions.bin"])>0x8000||
  len(images["esp32s3-firmware.bin"])>espS3BackupSize-0x10000{
  return errors.New("firmware images overlap ESP32-S3 flash layout")
 }
 return nil
}
func flashTargetForIdentity(identity esp32Probe)(string,string,error){
 switch {case identity.Chip=="ESP32-S3"&&identity.FlashSize=="16MB":return "esp32s3","5.5.6",nil;case identity.Chip=="ESP32-P4"&&identity.FlashSize=="32MB":return "esp32p4","6.1.1",nil;default:return "","",errors.New("unsupported detected chip or flash capacity")}
}
func verifyP4ImageLayout(images map[string][]byte)error{
 if len(images)!=3{return errors.New("incomplete P4 images")}
 for _,name:=range flashNames("esp32p4"){b:=images[name];if len(b)<1024||len(b)>flashSourceMaxBytes{return errors.New("invalid P4 image length")};if strings.HasSuffix(name,"partitions.bin"){if binary.LittleEndian.Uint16(b)!=0x50aa||len(b)>0x1000{return errors.New("invalid P4 partition table")}}else if b[0]!=0xe9||binary.LittleEndian.Uint16(b[12:14])!=18{return errors.New("P4 image chip mismatch")}}
 if len(images["esp32p4-bootloader.bin"])>0x6000{return errors.New("P4 bootloader overlaps partition table")}
 table:=images["esp32p4-partitions.bin"];app:=images["esp32p4-firmware.bin"];found:=false;end:=uint64(0x9000)
 for offset:=0;offset+32<=len(table);offset+=32{entry:=table[offset:offset+32];magic:=binary.LittleEndian.Uint16(entry);if magic==0xffff||magic==0xebeb{break};if magic!=0x50aa{return errors.New("invalid P4 partition entry")};start:=uint64(binary.LittleEndian.Uint32(entry[4:8]));size:=uint64(binary.LittleEndian.Uint32(entry[8:12]));if size==0||start<end||start+size>32*1024*1024{return errors.New("overlapping or out-of-range P4 partition")};end=start+size;if entry[2]==0&&entry[3]==0&&start==0x10000&&uint64(len(app))<=size{found=true}}
 if !found{return errors.New("P4 factory partition does not contain application")};return nil
}
func runFlashCommand(ctx context.Context,home,eim,port,command string)(string,error){
 return runBoundedCommand(ctx,home,home,eim,"--do-not-track","true","run",
  "python -m esptool --chip esp32s3 --port "+port+" --baud "+flashBaud+" "+command,
  "v"+flashVersion)
}

// SDK selection is pinned by flashTargetForIdentity: S3 uses esptool 4.x,
// P4 uses the newer hyphenated esptool CLI. Do not retry writes with alternate syntax.
func flashCommands(target string)(write,verify string,err error){
 switch target{case "esp32s3":return "write_flash","verify_flash",nil;case "esp32p4":return "write-flash","verify-flash",nil;default:return "","",errors.New("unsupported flash target")}
}

func flashWriteArgs(target string,paths map[string]string)([]string,error){
 boot:="0x0"
 switch target{case "esp32s3":case "esp32p4":boot="0x2000";default:return nil,errors.New("unsupported flash target")}
 write,_,err:=flashCommands(target);if err!=nil{return nil,err}
 args:=[]string{write}
 for i,name:=range flashNames(target){
  path:=paths[name]
  if path==""||!filepath.IsAbs(path)||filepath.Base(path)!=name||strings.ContainsAny(path," \t\r\n"){return nil,fmt.Errorf("invalid staged image path for %s",name)}
  args=append(args,[]string{boot,"0x8000","0x10000"}[i],path)
 }
 return args,nil
}

func flashESP32Managed(c config,jobID,port,expectedMAC,sourceJobID,backupJobID,securityJobID string)(string,error){
 if runtime.GOOS!="linux"{return "",errors.New("ESP32-S3 flash requires Linux")}
 for _,id:=range []string{jobID,sourceJobID,securityJobID}{
  if !smokeJobPattern.MatchString(id){return "",errors.New("flash requires bounded approved job IDs")}
 }
 if !exactMACPattern.MatchString(expectedMAC){return "",errors.New("exact expected MAC required")}
 if err:=validateESP32Port(port);err!=nil{return "",err}
 if sourceJobID==jobID||securityJobID==jobID||securityJobID==sourceJobID{
  return "",errors.New("flash evidence jobs must be distinct")
 }
 identity,err:=probeVerifiedESP32Identity(port,expectedMAC)
 if err!=nil{return "",err}
 target,sdk,err:=flashTargetForIdentity(identity);if err!=nil{return "",err}
 if err:=verifyControllerFlashEvidence(c,jobID,backupJobID,securityJobID,port,expectedMAC,identity);err!=nil{return "",err}
 eim:=eimBinaryPath(runtime.GOARCH)
 home:=espRuntimeHome()
 if err:=checkEIMVersion(eim);err!=nil{return "",err}
 if err:=checkESPIdfVersion(eim,sdk);err!=nil{return "",err}
 run:=func(ctx context.Context,command string)(string,error){return runBoundedCommand(ctx,home,home,eim,"--do-not-track","true","run","python -m esptool --chip "+target+" --port "+port+" --baud "+flashBaud+" "+command,"v"+sdk)}
 securityCtx,securityCancel:=context.WithTimeout(context.Background(),60*time.Second)
 sec,err:=run(securityCtx,"get_security_info")
 securityCancel()
 if err!=nil{return "",fmt.Errorf("failed live security inspection: %w",err)}
 if err:=flashSecurityAllowsPlaintext(sec);err!=nil{return "",err}
 images,err:=fetchVerifiedFlashBundle(c,jobID,sourceJobID,target)
 if err!=nil{return "",err}
 if target=="esp32p4"{err=verifyP4ImageLayout(images)}else{err=verifyFlashImageLayout(images)};if err!=nil{return "",err}
 // Reprobe after artifact retrieval, which can take time. Never use a port
 // descriptor alone to authorize a write to a possibly reconnected device.
 if after,err:=probeVerifiedESP32Identity(port,expectedMAC);err!=nil||after.Chip!=identity.Chip||after.FlashSize!=identity.FlashSize{return "",fmt.Errorf("device changed before flashing: %v",err)}
 dir:=filepath.Join(dataDir,"flash-staging","pending-"+jobID)
 if err:=os.MkdirAll(dir,0700);err!=nil{return "",err}
 defer os.RemoveAll(dir)
 paths:=make(map[string]string,len(images))
 for _,name:=range flashNames(target){
  p:=filepath.Join(dir,name)
  if err:=os.WriteFile(p,images[name],0600);err!=nil{return "",err}
  paths[name]=p
 }
 // The write is the only intentionally destructive operation. Never enable
 // skip-erase or arbitrary arguments. The preset writes only 3 vetted areas.
 bootOffset:="0x0";if target=="esp32p4"{bootOffset="0x2000"}
 pairs:=[]struct{offset,name string}{{bootOffset,target+"-bootloader.bin"},{"0x8000",target+"-partitions.bin"},{"0x10000",target+"-firmware.bin"}}
 args,err:=flashWriteArgs(target,paths);if err!=nil{return "",err}
 _,verifyCommand,err:=flashCommands(target);if err!=nil{return "",err}
 ctx,cancel:=context.WithTimeout(context.Background(),8*time.Minute)
 defer cancel()
 command:=strings.Join(args," ")
 if _,err:=run(ctx,command);err!=nil{
  return "",fmt.Errorf("%s flash failed: %w",identity.Chip,err)
 }
 // Readback comparison is mandatory, and failure is never reported as success.
 for _,pair:=range pairs{
  verifyCtx,verifyCancel:=context.WithTimeout(context.Background(),90*time.Second)
  _,verifyErr:=run(verifyCtx,verifyCommand+" "+pair.offset+" "+paths[pair.name])
  verifyCancel()
  if verifyErr!=nil{return "",fmt.Errorf("%s post-write readback verification failed for %s: %w",identity.Chip,pair.name,verifyErr)}
 }
 return fmt.Sprintf("%s %s: three source-verified images written and readback-verified",identity.Chip,expectedMAC),nil
}
