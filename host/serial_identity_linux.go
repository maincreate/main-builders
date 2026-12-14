//go:build linux

package main

import(
 "errors"
 "os"
 "path/filepath"
 "strings"
 "syscall"
)

type serialCandidate struct{port,identity string}
func serialStableIdentity(identity string)string{
 fields:=strings.SplitN(identity,"|",4)
 if len(fields)!=4||fields[1]==""||fields[2]==""||fields[3]==""{return ""}
 return strings.Join(fields[1:],"|")
}
// A serial number is not necessarily unique, especially for cheap bridges
// and composite USB devices. Do not guess when two tty endpoints match.
func selectSerialCandidate(enrolled string,inventory []serialCandidate)(serialCandidate,error){
 key:=serialStableIdentity(enrolled)
 if key==""{return serialCandidate{},errors.New("stable USB identity unavailable")}
 var found serialCandidate
 for _,c:=range inventory{
  if serialStableIdentity(c.identity)!=key{continue}
  if found.port!=""{return serialCandidate{},errors.New("ambiguous USB serial identity")}
  found=c
 }
 if found.port==""{return found,errors.New("enrolled USB device unavailable")}
 return found,nil
}
func discoverSerialCandidates()[]serialCandidate{
 entries,e:=os.ReadDir("/sys/class/tty");if e!=nil{return nil}
 candidates:=[]serialCandidate{}
 for _,entry:=range entries{
  port:=filepath.Join("/dev",entry.Name());if !esp32PortName.MatchString(port){continue}
  if identity,e:=serialUSBIdentity(port);e==nil{candidates=append(candidates,serialCandidate{port,identity})}
 }
 return candidates
}
// Caller owns ioMu. Move the registry key while holding its lock so a
// firmware tool or another capture cannot claim the newly enumerated tty.
func (s *serialCapture) reconnectSerial(baud uint32,access int)(int,error){
 candidate,e:=selectSerialCandidate(s.identity,discoverSerialCandidates());if e!=nil{return -1,e}
 serialCaptureState.Lock();defer serialCaptureState.Unlock()
 if old:=serialCaptureState.sessions[candidate.port];old!=nil&&old!=s{
  select{case <-old.done:default:return -1,errors.New("matching port owned by another capture")}
 }
 fd,e:=openSerialMode(candidate.port,candidate.identity,baud,access);if e!=nil{return -1,e}
 // Verify the candidate remains unique after open as well.
 confirmed,e:=selectSerialCandidate(s.identity,discoverSerialCandidates())
 if e!=nil||confirmed!=candidate{syscall.Close(fd);return -1,errors.New("USB inventory changed during reconnect")}
 previous:=s.port
 if previous!=candidate.port||s.identity!=candidate.identity{
  if serialCaptureState.sessions[previous]==s{delete(serialCaptureState.sessions,previous)}
  s.mu.Lock();s.port=candidate.port;s.identity=candidate.identity;s.mu.Unlock()
  serialCaptureState.sessions[candidate.port]=s
  if s.rolling{if e=saveSerialEnrollmentsLocked("");e!=nil{s.event("serial re-enrollment persistence failed: "+e.Error())}}
  s.event("USB identity followed from "+previous+" to "+candidate.port)
 }
 return fd,nil
}
