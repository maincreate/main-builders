package main
import("errors";"fmt";"strconv";"strings";"time")
func touchCommand(x0,y0,x1,y1,duration string)(string,error){
 values:=[]string{x0,y0,x1,y1,duration}
 for i,v:=range values{
  n,e:=strconv.ParseUint(v,10,16);if e!=nil||strconv.FormatUint(n,10)!=v{return "",errors.New("invalid touch coordinate or duration")}
  if i==4&&(n<30||n>5000){return "",errors.New("touch duration must be 30–5000 ms")}
 }
 return "MC1 TOUCH "+strings.Join(values," ")+"\n",nil
}
// Nonce-bound responses ensure an unrelated console line cannot satisfy a handshake.
// No retries: a transport timeout after writing is an uncertain outcome.
func touchResponse(line,nonce string)bool{return strings.TrimSuffix(strings.TrimSuffix(line,"\n"),"\r")=="MC1 READY "+nonce}
func touchAccepted(line string)bool{return strings.TrimSuffix(strings.TrimSuffix(line,"\n"),"\r")=="MC1 ACCEPTED"}
func touchComplete(line string)bool{return strings.TrimSuffix(strings.TrimSuffix(line,"\n"),"\r")=="MC1 COMPLETE"}
func touchTimeout(stage string)error{return fmt.Errorf("synthetic input %s timed out; outcome may be uncertain",stage)}
const touchHandshakeTimeout=2*time.Second
