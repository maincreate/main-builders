package main

import (
 "strings"
 "testing"
)

func TestManagedBackupRejectsInvalidJobAndPortBeforeAnyHardwareWork(t *testing.T){
 _,err:=backupESP32Managed(config{},"../escape","/dev/ttyACM0","44:bd:8d:78:15:e8")
 if err==nil||!strings.Contains(err.Error(),"job ID"){t.Fatalf("unexpected invalid job result: %v",err)}
 for _,port:=range []string{"/dev/ttyS0","/dev/ttyACM0;sh","/tmp/ttyACM0",""}{
  _,err:=backupESP32Managed(config{},"0123456789abcdef0123456789abcdef",port,"44:bd:8d:78:15:e8")
  if err==nil||!strings.Contains(err.Error(),"canonical"){t.Fatalf("untrusted port %q was not rejected: %v",port,err)}
 }
}
func TestBackupConstantsRemainWithinFabricUploadLimit(t *testing.T){
 if backupPartSize!=4*1024*1024||espS3BackupSize!=16*1024*1024{
  t.Fatalf("unexpected backup bounds: %d / %d",backupPartSize,espS3BackupSize)
 }
 if espS3BackupSize%backupPartSize!=0||backupPartSize>8*1024*1024{
  t.Fatal("backup is not evenly split into permitted Fabric asset sizes")
 }
 if espBackupVersion!="5.5.6"{t.Fatal("backup must use the vetted installed esptool")}
 if backupSerialBaud!="460800"{t.Fatal("backup must use fixed, tested 460800 baud")}
}
func TestExpectedDeviceIdentityRequiresCanonicalMAC(t *testing.T){
 for _,mac:=range []string{"","44:BD:8D:78:15:E8","44:bd:8d:78:15:e8;sh","44:bd:8d:78:15","zz:bd:8d:78:15:e8"}{
  if exactMACPattern.MatchString(mac){t.Fatalf("accepted invalid MAC: %q",mac)}
 }
 if !exactMACPattern.MatchString("44:bd:8d:78:15:e8"){t.Fatal("expected valid canonical device MAC")}
}

func TestGenericBackupFlashCapacity(t *testing.T){
 for _,n:=range []struct{label string; bytes int}{{"512KB",512*1024},{"4MB",4*1024*1024},{"16MB",16*1024*1024},{"32MB",32*1024*1024},{"64MB",64*1024*1024}}{
  got,err:=backupFlashBytes(n.label);if err!=nil||got!=n.bytes{t.Fatalf("capacity %s: %d %v",n.label,got,err)}
 }
 for _,v:=range []string{"","unknown","128MB","0MB","16MB;sh"}{if _,err:=backupFlashBytes(v);err==nil{t.Fatalf("accepted %q",v)}}
 for _,v:=range []string{"ESP32","ESP32-S3","ESP32-P4","ESP32-C3","ESP32-C6","ESP32-H2"}{if !backupChipPattern.MatchString(v){t.Fatalf("rejected %q",v)}}
 if backupChipPattern.MatchString("ESP8266"){t.Fatal("accepted non-ESP32 chip")}
}
