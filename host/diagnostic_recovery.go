package main

import (
 "archive/zip"
 "bufio"
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "sort"
 "strings"
 "time"
)

// Only verified remote copies may be evicted. If all five sessions are
// uncollected, refuse new recording rather than silently losing evidence.
func reserveDiagnosticSession()error{
 entries,e:=os.ReadDir(diagnosticRoot());if os.IsNotExist(e){return nil};if e!=nil{return e}
 type candidate struct{path string;at time.Time}
 count:=0;var collected []candidate
 for _,entry:=range entries{
  if !entry.IsDir()||!smokeJobPattern.MatchString(entry.Name()){continue};count++
  dir:=filepath.Join(diagnosticRoot(),entry.Name())
  if info,e:=os.Stat(filepath.Join(dir,".collected"));e==nil&&info.Mode().IsRegular(){collected=append(collected,candidate{dir,info.ModTime()})}
 }
 sort.Slice(collected,func(i,j int)bool{return collected[i].at.Before(collected[j].at)})
 for _,c:=range collected{
  if count<5{break}
  if e=os.RemoveAll(c.path);e!=nil{return e};count--
 }
 if count>=5{return errors.New("five local diagnostic sessions retained; collect an existing bundle to the Platform before starting another")}
 return nil
}

// An abrupt restart ends the recording window; do not claim that frames or
// bytes during downtime were captured. Reconstruct the on-disk evidence
// inventory, retain original frames, and publish an explicitly partial ZIP.
func recoverInterruptedDiagnostics()error{
 entries,e:=os.ReadDir(diagnosticRoot());if os.IsNotExist(e){return nil};if e!=nil{return e}
 var failures []string
 for _,entry:=range entries{
  if !entry.IsDir()||!smokeJobPattern.MatchString(entry.Name()){continue}
  dir:=filepath.Join(diagnosticRoot(),entry.Name())
  if e=recoverDiagnosticDirectory(dir,entry.Name());e!=nil{failures=append(failures,entry.Name()+": "+e.Error())}
 }
 if len(failures)>0{return errors.New(strings.Join(failures,"; "))}
 return nil
}
func recoverDiagnosticDirectory(dir,id string)error{
 raw,e:=os.ReadFile(filepath.Join(dir,"session.json"));if e!=nil{return e}
 var meta diagnosticMetadata
 if e=json.Unmarshal(raw,&meta);e!=nil||meta.ID!=id||meta.Start.IsZero()||!meta.Deadline.After(meta.Start){return errors.New("invalid session metadata")}
 if meta.State=="ready"||meta.State=="partial"{
  if z,e:=zip.OpenReader(filepath.Join(dir,"support.zip"));e==nil{z.Close();return nil}
 }
 frames:=[]diagnosticFrame{}
 end:=meta.Start
 timeline,e:=os.Open(filepath.Join(dir,"timeline.jsonl"));if e!=nil{return e}
 scanner:=bufio.NewScanner(timeline);scanner.Buffer(make([]byte,4096),64*1024)
 for scanner.Scan(){
  var event struct{At time.Time;Kind,Detail string}
  if json.Unmarshal(scanner.Bytes(),&event)!=nil||event.At.Before(meta.Start)||event.At.After(meta.Deadline){continue}
  if event.At.After(end){end=event.At}
  if event.Kind=="camera_frame"&&event.Detail==fmt.Sprintf("frame-%06d.jpg",len(frames)){
   if info,e:=os.Lstat(filepath.Join(dir,event.Detail));e==nil&&info.Mode().IsRegular()&&info.Size()>0{frames=append(frames,diagnosticFrame{event.Detail,event.At})}
  }
 }
 scanErr:=scanner.Err();timeline.Close();if scanErr!=nil{return scanErr}
 names:=[]string{"session.json","timeline.json","README.txt"}
 if meta.Port!=""{
  info,e:=os.Stat(filepath.Join(dir,"serial.log"));if e!=nil{return e}
  if info.ModTime().After(end){end=info.ModTime()};names=append(names,"serial.log")
 }
 if meta.End.After(end){end=meta.End}
 if end.After(meta.Deadline){end=meta.Deadline}
 meta.End=end;meta.DurationSeconds=end.Sub(meta.Start).Seconds();meta.State="partial";meta.Reason="recovered after interrupted recording or packaging; original frames retained locally";meta.Frames=len(frames)
 if meta.CameraID!=""&&len(frames)>0&&end.After(meta.Start){if e=encodeDiagnosticVideo(dir,meta,frames);e==nil{names=append(names,"recording.mp4")}else{meta.Reason+="; video unavailable: "+e.Error()}}
 if e=exportDiagnosticTimeline(dir,meta);e!=nil{return e}
 if e=atomicDiagnosticJSON(filepath.Join(dir,"frames.json"),frames);e!=nil{return e}
 if e=os.WriteFile(filepath.Join(dir,"README.txt"),[]byte("Interrupted diagnostic session. This partial archive contains recovered on-disk evidence only; no recording occurred during downtime. Timeline elapsed_seconds matches the video start if a video was recovered. Original source frames are retained locally. Review sensitive content before sharing.\n"),0600);e!=nil{return e}
 if e=atomicDiagnosticJSON(filepath.Join(dir,"session.json"),meta);e!=nil{return e}
 if _,e=writeDiagnosticZIP(dir,names);e!=nil{meta.State="package_failed";_ = atomicDiagnosticJSON(filepath.Join(dir,"session.json"),meta);return e}
 return nil
}
