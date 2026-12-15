package main

// Persistent diagnostic evidence is deliberately independent of the Platform
// and of browser/preview lifetimes. All names below are generated, not paths
// supplied by the caller. Keep the source files when packaging fails.
import (
 "archive/zip"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "strings"
 "sync"
 "syscall"
 "time"
)

const diagnosticEvidenceLimit int64 = 512*1024*1024
const diagnosticReserveBytes uint64 = 256*1024*1024

type diagnosticMetadata struct {
 ID string `json:"id"`
 Port string `json:"port,omitempty"`
 Baud string `json:"baud,omitempty"`
 USBIdentityHash string `json:"usb_identity_hash,omitempty"`
 CameraID string `json:"camera_id,omitempty"`
 CameraWarning string `json:"camera_warning,omitempty"`
 FPS int `json:"fps,omitempty"`
 Start time.Time `json:"started_at"`
 Deadline time.Time `json:"deadline"`
 End time.Time `json:"ended_at,omitempty"`
 DurationSeconds float64 `json:"duration_seconds"`
 State string `json:"state"`
 Reason string `json:"reason,omitempty"`
 Bytes int64 `json:"source_bytes"`
 Frames int `json:"frames"`
}
type diagnosticFrame struct {
 File string `json:"file"`
 At time.Time `json:"at"`
}
type diagnosticEvidence struct {
 mu sync.Mutex
 dir string
 meta diagnosticMetadata
 frames []diagnosticFrame
 serial, timeline *os.File
 closed bool
}
func diagnosticCheckSpace(root string,required uint64)error{
 var st syscall.Statfs_t
 if e:=syscall.Statfs(root,&st);e!=nil{return e}
 if st.Bavail*uint64(st.Bsize)<required{return errors.New("insufficient free space for diagnostic evidence")};return nil
}
func diagnosticRoot() string {return filepath.Join(dataDir,"diagnostics")}
func atomicDiagnosticJSON(path string,v any)error{
 f,e:=os.CreateTemp(filepath.Dir(path),".metadata-");if e!=nil{return e}
 defer os.Remove(f.Name())
 enc:=json.NewEncoder(f);enc.SetIndent("","  ")
 if e=enc.Encode(v);e==nil{e=f.Sync()}
 if ce:=f.Close();e==nil{e=ce}
 if e!=nil{return e};return os.Rename(f.Name(),path)
}
func newDiagnosticEvidence(root string,meta diagnosticMetadata)(*diagnosticEvidence,error){
 if !smokeJobPattern.MatchString(meta.ID)||meta.Start.IsZero()||!meta.Deadline.After(meta.Start){return nil,errors.New("invalid diagnostic session")}
 if e:=os.MkdirAll(root,0700);e!=nil{return nil,e}
 if e:=diagnosticCheckSpace(root,diagnosticReserveBytes+uint64(diagnosticEvidenceLimit)*2);e!=nil{return nil,e}
 dir:=filepath.Join(root,meta.ID)
 if e:=os.Mkdir(dir,0700);e!=nil{return nil,e}
 d:=&diagnosticEvidence{dir:dir,meta:meta}
 fail:=func(e error)(*diagnosticEvidence,error){if d.serial!=nil{d.serial.Close()};if d.timeline!=nil{d.timeline.Close()};return nil,e}
 var e error
 d.timeline,e=os.OpenFile(filepath.Join(dir,"timeline.jsonl"),os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if e!=nil{return fail(e)}
 if meta.Port!=""{d.serial,e=os.OpenFile(filepath.Join(dir,"serial.log"),os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if e!=nil{return fail(e)}}
 d.meta.State="recording"
 if e=atomicDiagnosticJSON(filepath.Join(dir,"session.json"),d.meta);e!=nil{return fail(e)}
 return d,nil
}
func (d *diagnosticEvidence) addEventLocked(at time.Time,kind,detail string)error{
 b,e:=json.Marshal(map[string]any{"at":at.UTC(),"kind":kind,"detail":detail});if e!=nil{return e}
 b=append(b,'\n')
 if int64(len(b))>diagnosticEvidenceLimit-d.meta.Bytes{return errors.New("diagnostic byte limit reached")}
 n,e:=d.timeline.Write(b);d.meta.Bytes+=int64(n);return e
}
func (d *diagnosticEvidence) appendSerial(at time.Time,data []byte)error{
 d.mu.Lock();defer d.mu.Unlock()
 if d.closed||d.serial==nil||at.Before(d.meta.Start)||!at.Before(d.meta.Deadline){return nil}
 line:=append([]byte("["+at.UTC().Format(time.RFC3339Nano)+"] "),serialSupportLog(data)...)
 if len(line)==0||line[len(line)-1]!='\n'{line=append(line,'\n')}
 if int64(len(line))>diagnosticEvidenceLimit-d.meta.Bytes{return errors.New("diagnostic byte limit reached")}
 n,e:=d.serial.Write(line);d.meta.Bytes+=int64(n);return e
}
func (d *diagnosticEvidence) appendFrame(at time.Time,jpeg []byte)error{
 d.mu.Lock();defer d.mu.Unlock()
 if d.closed||at.Before(d.meta.Start)||!at.Before(d.meta.Deadline){return nil}
 if len(jpeg)<4||jpeg[0]!=255||jpeg[1]!=216||jpeg[len(jpeg)-2]!=255||jpeg[len(jpeg)-1]!=217{return errors.New("invalid diagnostic frame")}
 if int64(len(jpeg))>diagnosticEvidenceLimit-d.meta.Bytes{return errors.New("diagnostic byte limit reached")}
 name:=fmt.Sprintf("frame-%06d.jpg",len(d.frames))
 if e:=os.WriteFile(filepath.Join(d.dir,name),jpeg,0600);e!=nil{return e}
 fr:=diagnosticFrame{name,at.UTC()}
 // Append a durable timestamp record per frame, not a synthesized frame clock.
 d.meta.Bytes+=int64(len(jpeg))
 if e:=d.addEventLocked(at,"camera_frame",name);e!=nil{return e}
 d.frames=append(d.frames,fr);d.meta.Frames=len(d.frames)
 return nil
}
func (d *diagnosticEvidence) finish(at time.Time,reason string)error{
 d.mu.Lock();defer d.mu.Unlock()
 if d.closed{return nil}
 if at.After(d.meta.Deadline){at=d.meta.Deadline}
 d.meta.End=at;d.meta.DurationSeconds=at.Sub(d.meta.Start).Seconds();d.meta.Reason=reason;d.meta.State="captured"
 var first error
 for _,f:=range []*os.File{d.serial,d.timeline}{if f!=nil{if e:=f.Sync();e!=nil&&first==nil{first=e};if e:=f.Close();e!=nil&&first==nil{first=e}}}
 d.closed=true
 if first!=nil{d.meta.State="incomplete";d.meta.Reason=first.Error()}
 if e:=atomicDiagnosticJSON(filepath.Join(d.dir,"frames.json"),d.frames);e!=nil&&first==nil{first=e}
 if e:=atomicDiagnosticJSON(filepath.Join(d.dir,"session.json"),d.meta);e!=nil&&first==nil{first=e}
 return first
}
// Package completed, verified files without loading them into RAM. Source
// frames are retained locally for recovery; MP4 is the normal bundle format.
func writeDiagnosticZIP(dir string,names []string)(string,error){
 tmp,e:=os.CreateTemp(dir,".support-");if e!=nil{return "",e}
 defer os.Remove(tmp.Name());defer tmp.Close()
 z:=zip.NewWriter(tmp)
 var checks strings.Builder
 seen:=map[string]bool{}
 for _,name:=range names{
  if name==""||filepath.Base(name)!=name||name=="support.zip"||name=="checksums.sha256"||seen[name]{return "",errors.New("invalid diagnostic archive entry")}
  seen[name]=true
  path:=filepath.Join(dir,name)
  info,e:=os.Lstat(path);if e!=nil{return "",e};if !info.Mode().IsRegular(){return "",errors.New("diagnostic entry is not a regular file")}
  f,e:=os.Open(path);if e!=nil{return "",e}
  w,e:=z.Create(name);if e!=nil{f.Close();return "",e}
  h:=sha256.New();_,e=io.Copy(io.MultiWriter(w,h),f);f.Close();if e!=nil{return "",e}
  fmt.Fprintf(&checks,"%s  %s\n",hex.EncodeToString(h.Sum(nil)),name)
 }
 w,e:=z.Create("checksums.sha256");if e!=nil{return "",e}
 if _,e=io.WriteString(w,checks.String());e!=nil{return "",e}
 if e=z.Close();e!=nil{return "",e}
 if e=tmp.Sync();e!=nil{return "",e}
 if e=tmp.Close();e!=nil{return "",e}
 path:=filepath.Join(dir,"support.zip")
 if e=os.Rename(tmp.Name(),path);e!=nil{return "",e}
 return path,nil
}
