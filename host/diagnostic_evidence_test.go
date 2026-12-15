package main

import(
 "archive/zip"
 "bytes"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "image"
 "image/color"
 "image/jpeg"
 "io"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)
func sampleDiagnosticJPEG(t *testing.T)[]byte{
 t.Helper();img:=image.NewRGBA(image.Rect(0,0,32,32));for y:=0;y<32;y++{for x:=0;x<32;x++{img.Set(x,y,color.RGBA{240,10,10,255})}}
 var b bytes.Buffer;if e:=jpeg.Encode(&b,img,nil);e!=nil{t.Fatal(e)};return b.Bytes()
}
func TestDiagnosticEvidenceZIP(t *testing.T){
 root:=t.TempDir();start:=time.Now().UTC()
 meta:=diagnosticMetadata{ID:"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",Port:"/dev/ttyACM0",Baud:"2000000",Start:start,Deadline:start.Add(time.Minute)}
 d,e:=newDiagnosticEvidence(root,meta);if e!=nil{t.Fatal(e)}
 if e=d.appendSerial(start.Add(time.Millisecond),[]byte("boot\n"));e!=nil{t.Fatal(e)}
 if e=d.appendSerial(start.Add(time.Second),[]byte("[capture] USB tty removed"));e!=nil{t.Fatal(e)}
 if e=d.appendSerial(start.Add(2*time.Second),[]byte("Guru Meditation Error"));e!=nil{t.Fatal(e)}
 if e=d.appendSerial(start.Add(time.Minute),[]byte("outside session"));e!=nil{t.Fatal(e)}
 if e=d.finish(start.Add(3*time.Second),"stopped");e!=nil{t.Fatal(e)}
 if e=packageDiagnosticEvidence(d.dir,d.meta,d.frames);e!=nil{t.Fatal(e)}
 z,e:=zip.OpenReader(filepath.Join(d.dir,"support.zip"));if e!=nil{t.Fatal(e)};defer z.Close()
 files:=map[string][]byte{}
 for _,f:=range z.File{r,e:=f.Open();if e!=nil{t.Fatal(e)};files[f.Name],e=io.ReadAll(r);r.Close();if e!=nil{t.Fatal(e)}}
 if _,ok:=files["recording.mp4"];ok{t.Fatal("serial-only bundle must not require or include video")}
 for _,name:=range []string{"timeline.jsonl","frames.json"}{if _,ok:=files[name];ok{t.Fatalf("internal file exported: %s",name)}}
 var timeline diagnosticTimelineExport
 if e=json.Unmarshal(files["timeline.json"],&timeline);e!=nil{t.Fatal(e)}
 if timeline.DurationSeconds!=3{t.Fatalf("incorrect duration: %v",timeline.DurationSeconds)}
 found:=false;for _,ev:=range timeline.Events{if ev.Event=="processor_panic"&&ev.ElapsedSeconds==2&&ev.Timestamp.Equal(start.Add(2*time.Second)){found=true}}
 if !found{t.Fatalf("missing synchronized panic marker: %+v",timeline.Events)}
 log:=string(files["serial.log"])
 if !strings.Contains(log,"boot")||!strings.Contains(log,"USB tty removed")||!strings.Contains(log,"Guru Meditation Error")||strings.Contains(log,"outside session"){t.Fatal("wrong session contents",log)}
 for n,b:=range files{if n=="checksums.sha256"{continue};hash:=sha256.Sum256(b);if !strings.Contains(string(files["checksums.sha256"]),hex.EncodeToString(hash[:])+"  "+n){t.Fatalf("checksum missing for %s",n)}}
 var report diagnosticMetadata;if e=json.Unmarshal(files["session.json"],&report);e!=nil||report.State!="ready"{t.Fatalf("invalid session report %+v %v",report,e)}
 if _,e=writeDiagnosticZIP(d.dir,[]string{"../session.json"});e==nil{t.Fatal("unsafe archive name accepted")}
}
func TestDiagnosticVideoPreservesTimeAndGaps(t *testing.T){
 root:=t.TempDir();start:=time.Now().UTC()
 meta:=diagnosticMetadata{ID:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",CameraID:"depthai:test",FPS:5,Start:start,Deadline:start.Add(10*time.Second)}
 d,e:=newDiagnosticEvidence(root,meta);if e!=nil{t.Fatal(e)}
 jpegBytes:=sampleDiagnosticJPEG(t)
 if e=d.appendFrame(start,jpegBytes);e!=nil{t.Fatal(e)}
 if e=d.appendFrame(start.Add(time.Second),jpegBytes);e!=nil{t.Fatal(e)}
 if e=d.finish(start.Add(2*time.Second),"stopped");e!=nil{t.Fatal(e)}
 var out bytes.Buffer
 if e=diagnosticVideoFrames(&out,d.dir,d.meta,d.frames);e!=nil{t.Fatal(e)}
 raw:=out.Bytes()
 if n:=bytes.Count(raw,[]byte{255,216});n!=10{t.Fatalf("expected 10 video ticks, got %d",n)}
 if bytes.Count(raw,jpegBytes)!=6{t.Fatal("gap was not replaced by placeholder frames")}
 if e=exportDiagnosticTimeline(d.dir,d.meta);e!=nil{t.Fatal(e)}
 data,e:=os.ReadFile(filepath.Join(d.dir,"timeline.json"));if e!=nil{t.Fatal(e)}
 var timeline diagnosticTimelineExport;if e=json.Unmarshal(data,&timeline);e!=nil{t.Fatal(e)}
 if timeline.DurationSeconds!=2||len(timeline.Events)!=2{t.Fatalf("unexpected timeline: %+v",timeline)}
 for _,ev:=range timeline.Events{if ev.Event=="camera_frame"{t.Fatal("internal frame marker leaked")}}
}

// Interrupted sessions must export the same public timeline format.
func TestRecoveredDiagnosticTimeline(t *testing.T){
 root:=t.TempDir();start:=time.Now().UTC()
 meta:=diagnosticMetadata{ID:"cccccccccccccccccccccccccccccccc",Port:"/dev/ttyACM0",Baud:"2000000",Start:start,Deadline:start.Add(time.Minute)}
 d,e:=newDiagnosticEvidence(root,meta);if e!=nil{t.Fatal(e)}
 if e=d.appendSerial(start.Add(time.Second),[]byte("Guru Meditation Error"));e!=nil{t.Fatal(e)}
 if e=d.finish(start.Add(2*time.Second),"interrupted");e!=nil{t.Fatal(e)}
 if e=recoverDiagnosticDirectory(d.dir,meta.ID);e!=nil{t.Fatal(e)}
 z,e:=zip.OpenReader(filepath.Join(d.dir,"support.zip"));if e!=nil{t.Fatal(e)};defer z.Close()
 found:=false;for _,f:=range z.File{if f.Name=="timeline.json"{found=true};if f.Name=="timeline.jsonl"||f.Name=="frames.json"{t.Fatal("internal file exported")}}
 if !found{t.Fatal("missing recovered public timeline")}
}
