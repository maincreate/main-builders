//go:build linux

package main
import("crypto/rand";"encoding/hex";"encoding/json";"errors";"fmt";"strings";"syscall";"time")
func executeSyntheticTouch(c config,jobID,port,baudValue,x0,y0,x1,y1,duration string)(string,error){
 command,err:=touchCommand(x0,y0,x1,y1,duration);if err!=nil{return "",err}
 baud,err:=serialBaud(baudValue);if err!=nil{return "",err}
 // Fabric jobs are serialized; the independent receive-only session owns its port.
 if serialCaptureBusy(port){return "",errors.New("serial capture owns this port; stop capture before interaction")}
 identity,err:=serialUSBIdentity(port);if err!=nil{return "",err}
 fd,err:=openSerialMode(port,identity,baud,syscall.O_RDWR);if err!=nil{return "",err};defer syscall.Close(fd)
 var nonceBytes [16]byte;if _,err=rand.Read(nonceBytes[:]);err!=nil{return "",err};nonce:=hex.EncodeToString(nonceBytes[:])
 write:=func(value string)error{
  n,e:=syscall.Write(fd,[]byte(value));if e!=nil||n!=len(value){return errors.New("serial write incomplete; do not automatically retry")};return nil
 }
 // Preserve unconsumed lines across handshake and gesture acknowledgments.
 pending:="";buf:=make([]byte,512)
 await:=func(deadline time.Time,predicate func(string)bool)(bool,error){
  for time.Now().Before(deadline){
   for{idx:=strings.IndexByte(pending,'\n');if idx<0{break};line:=pending[:idx+1];pending=pending[idx+1:];if predicate(line){return true,nil};if strings.HasPrefix(line,"MC1 BUSY")||strings.HasPrefix(line,"MC1 INVALID"){return false,errors.New("instrumentation rejected command")}}
   n,e:=syscall.Read(fd,buf);if n>0{pending+=string(buf[:n]);if len(pending)>4096{pending=""}}
   if e!=nil&&e!=syscall.EAGAIN&&e!=syscall.EWOULDBLOCK&&e!=syscall.EINTR{return false,e}
   if n<=0{time.Sleep(10*time.Millisecond)}
  };return false,nil
 }
 if err=write("MC1 HELLO "+nonce+"\n");err!=nil{return "",err}
 ok,err:=await(time.Now().Add(touchHandshakeTimeout),func(line string)bool{return touchResponse(line,nonce)});if err!=nil{return "",err};if !ok{return "",errors.New("no matching development instrumentation handshake; gesture not sent")}
 if fresh,e:=serialUSBIdentity(port);e!=nil||fresh!=identity{return "",errors.New("USB attachment changed; gesture not sent")}
 if err=write(command);err!=nil{return "",err}
 ok,err=await(time.Now().Add(touchHandshakeTimeout),touchAccepted);if err!=nil{return "",err};if !ok{return "",touchTimeout("acceptance")}
 ok,err=await(time.Now().Add(7*time.Second),touchComplete);if err!=nil{return "",err};if !ok{return "",touchTimeout("completion")}
 receipt,_:=json.Marshal(map[string]any{"protocol":"MC1","port":port,"usb_identity":identity,"gesture":strings.TrimSpace(command),"accepted":true,"completed":true,"observed_visual_result":false,"at":time.Now().UTC()})
 if err=uploadFabricAsset(c,jobID,"touch-receipt.json","application/json",receipt);err!=nil{return "",fmt.Errorf("gesture completed but receipt upload failed: %w",err)}
 return "Synthetic gesture acknowledged and completed by development instrumentation; visual result not verified",nil
}
