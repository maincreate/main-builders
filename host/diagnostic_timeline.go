package main

import(
 "bufio"
 "encoding/json"
 "errors"
 "os"
 "path/filepath"
 "sort"
 "strings"
 "time"
)

type diagnosticTimelineEvent struct{
 Timestamp time.Time `json:"timestamp"`
 ElapsedSeconds float64 `json:"elapsed_seconds"`
 Event string `json:"event"`
 Detail string `json:"detail,omitempty"`
}
type diagnosticTimelineExport struct{
 StartedAt time.Time `json:"started_at"`
 EndedAt time.Time `json:"ended_at"`
 DurationSeconds float64 `json:"duration_seconds"`
 Events []diagnosticTimelineEvent `json:"events"`
 OmittedEvents int `json:"omitted_events,omitempty"`
}
func diagnosticSerialMarker(line string)string{
 lower:=strings.ToLower(line)
 switch{
 case strings.Contains(lower,"guru meditation")||strings.Contains(lower,"panic'ed")||strings.Contains(lower,"panic handler")||strings.Contains(lower,"abort() was called")||strings.Contains(lower,"load access fault")||strings.Contains(lower,"store access fault"):return "processor_panic"
 case strings.Contains(lower,"watchdog")||strings.Contains(lower,"wdt reset")||strings.Contains(lower,"wdt_rst"):return "watchdog"
 case strings.Contains(lower,"rebooting")||strings.Contains(lower,"rst:0x"):return "reset_or_reboot"
 }
 return ""
}
func exportDiagnosticTimeline(dir string,meta diagnosticMetadata)error{
 if meta.End.Before(meta.Start){return errors.New("invalid diagnostic timeline duration")}
 out:=diagnosticTimelineExport{StartedAt:meta.Start.UTC(),EndedAt:meta.End.UTC(),DurationSeconds:meta.End.Sub(meta.Start).Seconds(),Events:[]diagnosticTimelineEvent{}}
 add:=func(at time.Time,kind,detail string){
  if at.Before(meta.Start)||at.After(meta.End){return}
  // Bound export metadata without losing the complete original serial log.
  if len(out.Events)>=20000{out.OmittedEvents++;return}
  if len(detail)>2048{detail=detail[:2048]}
  out.Events=append(out.Events,diagnosticTimelineEvent{at.UTC(),at.Sub(meta.Start).Seconds(),kind,detail})
 }
 add(meta.Start,"recording_started","")
 if meta.CameraWarning!=""{add(meta.Start,"camera_unavailable",meta.CameraWarning)}
 journal,e:=os.Open(filepath.Join(dir,"timeline.jsonl"));if e!=nil{return e}
 scanner:=bufio.NewScanner(journal);scanner.Buffer(make([]byte,4096),64*1024)
 for scanner.Scan(){
  var event struct{At time.Time;Kind,Detail string}
  if json.Unmarshal(scanner.Bytes(),&event)!=nil||event.Kind=="camera_frame"{continue}
  kind:=event.Kind
  if kind=="serial_event"{
   lower:=strings.ToLower(event.Detail)
   switch{
   case strings.Contains(lower,"same usb device reconnected"):kind="usb_reconnected"
   case strings.Contains(lower,"removed")||strings.Contains(lower,"disconnected"):kind="usb_disconnected"
   }
  }
  add(event.At,kind,event.Detail)
 }
 e=scanner.Err();journal.Close();if e!=nil{return e}
 if meta.Port!=""{
  f,e:=os.Open(filepath.Join(dir,"serial.log"));if e!=nil{return e}
  scanner:=bufio.NewScanner(f);scanner.Buffer(make([]byte,4096),64*1024)
  var at time.Time
  // Each serial read chunk has its own UTC prefix. Continuation lines inherit
  // that receipt time. Do not mistake device-provided timestamps for video time.
  var tail string
  var priorKind string
  var priorAt time.Time
  for scanner.Scan(){
   line:=scanner.Text()
   if strings.HasPrefix(line,"["){
    if i:=strings.Index(line,"] ");i>1{
     if parsed,err:=time.Parse(time.RFC3339Nano,line[1:i]);err==nil{at=parsed;line=line[i+2:]}
    }
   }
   if at.IsZero()||strings.HasPrefix(line,"[capture]"){tail="";continue}
   joined:=tail+line
   kind:=diagnosticSerialMarker(line)
   if kind==""{kind=diagnosticSerialMarker(joined)}
   if kind!=""&&(kind!=priorKind||at.Sub(priorAt)>time.Second){
    detail:=line;if diagnosticSerialMarker(line)==""{detail=joined}
    add(at,kind,detail);priorKind=kind;priorAt=at
   }
   // Retain enough trailing text to recognize a marker split across reads.
   if len(line)>64{tail=line[len(line)-64:]}else{tail=line}
  }
  e=scanner.Err();f.Close();if e!=nil{return e}
 }
 // End marker is always retained, even if the event limit was reached.
 out.Events=append(out.Events,diagnosticTimelineEvent{meta.End.UTC(),out.DurationSeconds,"recording_ended",meta.Reason})
 sort.SliceStable(out.Events,func(i,j int)bool{return out.Events[i].Timestamp.Before(out.Events[j].Timestamp)})
 return atomicDiagnosticJSON(filepath.Join(dir,"timeline.json"),out)
}
