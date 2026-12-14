package main

import (
 "crypto/sha256"
 "encoding/hex"
 "errors"
)

func diagnosticUSBIdentityHash(identity string)string{
 key:=serialStableIdentity(identity);if key==""{return ""}
 sum:=sha256.Sum256([]byte(key));return hex.EncodeToString(sum[:])
}
type diagnosticDefaults struct{
 Port string `json:"port"`
 Product string `json:"product"`
 Description string `json:"description"`
 SerialNumber string `json:"serial_number"`
 Baud string `json:"baud"`
 BaudSource string `json:"baud_source"`
}
func chooseDiagnosticBaud(identityHash,currentBaud string,history []diagnosticMetadata)(string,string){
 if identityHash!=""{
  if _,e:=serialBaud(currentBaud);e==nil{return currentBaud,"Last known serial capture setting for this USB identity."}
  for _,s:=range history{
   if s.USBIdentityHash==identityHash{if _,e:=serialBaud(s.Baud);e==nil{return s.Baud,"Previous diagnostic setting for this USB identity."}}
  }
 }
 return "115200","Default; confirm the device baud rate."
}
func diagnosticDefaultsForPort(port string)(diagnosticDefaults,error){
 var d diagnosticDefaults
 if !esp32PortName.MatchString(port){return d,errors.New("invalid serial port")}
 devices,e:=scanUSBSerial();if e!=nil{return d,e}
 found:=false
 for _,device:=range devices{if device.Port==port{d.Port=port;d.Product=device.Product;d.Description=device.Description;d.SerialNumber=device.SerialNumber;found=true;break}}
 if !found{return d,errors.New("selected device is no longer connected")}
 identity,e:=serialUSBIdentity(port);hash:="";if e==nil{hash=diagnosticUSBIdentityHash(identity)}
 baud:=""
 serialCaptureState.Lock()
 if s:=serialCaptureState.sessions[port];s!=nil{s.mu.Lock();if hash!=""&&diagnosticUSBIdentityHash(s.identity)==hash{baud=s.baud};s.mu.Unlock()}
 serialCaptureState.Unlock()
 history,_:=listDiagnosticSessions()
 d.Baud,d.BaudSource=chooseDiagnosticBaud(hash,baud,history)
 return d,nil
}
