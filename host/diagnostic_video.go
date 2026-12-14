package main

import (
 "bytes"
 "context"
 "errors"
 "fmt"
 "image"
 "image/color"
 "image/draw"
 "image/jpeg"
 "io"
 "os"
 "os/exec"
 "path/filepath"
 "strconv"
 "time"
)

// Use a constant-rate playback clock anchored to session start. Missing
// frames are visibly gray, not time-compressed and not fabricated footage.
// Exact source frame timestamps remain available in frames.json/timeline.
func diagnosticVideoFrames(w io.Writer,dir string,meta diagnosticMetadata,frames []diagnosticFrame)error{
 if meta.FPS<1||meta.FPS>30||!meta.End.After(meta.Start){return errors.New("invalid video timeline")}
 if len(frames)==0{return errors.New("no captured camera frames")}
 duration:=meta.End.Sub(meta.Start)
 if duration>30*time.Minute{return errors.New("diagnostic video duration exceeds limit")}
 gap:=image.NewRGBA(image.Rect(0,0,1280,720))
 draw.Draw(gap,gap.Bounds(),&image.Uniform{C:color.RGBA{90,90,90,255}},image.Point{},draw.Src)
 var placeholder bytes.Buffer
 if e:=jpeg.Encode(&placeholder,gap,&jpeg.Options{Quality:75});e!=nil{return e}
 interval:=time.Second/time.Duration(meta.FPS)
 count:=(duration.Nanoseconds()*int64(meta.FPS)+int64(time.Second)-1)/int64(time.Second)
 index,last:=-1,-2
 var frame []byte
 for tick:=int64(0);tick<count;tick++{
  at:=meta.Start.Add(time.Duration(tick*int64(time.Second)/int64(meta.FPS)))
  for index+1<len(frames)&&!frames[index+1].At.After(at){index++}
  data:=placeholder.Bytes()
  if index>=0&&at.Sub(frames[index].At)<=2*interval{
   if index!=last{
    name:=frames[index].File
    if name!=fmt.Sprintf("frame-%06d.jpg",index){return errors.New("invalid source frame name")}
    var e error
    frame,e=os.ReadFile(filepath.Join(dir,name));if e!=nil{return e}
    last=index
   }
   data=frame
  }
  if _,e:=w.Write(data);e!=nil{return e}
 }
 return nil
}
func encodeDiagnosticVideo(dir string,meta diagnosticMetadata,frames []diagnosticFrame)error{
 if e:=diagnosticCheckSpace(dir,diagnosticReserveBytes);e!=nil{return e}
 ctx,cancel:=context.WithTimeout(context.Background(),20*time.Minute);defer cancel()
 path:=filepath.Join(dir,".recording.tmp.mp4")
 defer os.Remove(path)
 cmd:=exec.CommandContext(ctx,cameraFFmpeg,"-nostdin","-hide_banner","-loglevel","error","-y","-f","image2pipe","-framerate",strconv.Itoa(meta.FPS),"-vcodec","mjpeg","-i","pipe:0","-vf","scale=1280:720:force_original_aspect_ratio=decrease,pad=1280:720:(ow-iw)/2:(oh-ih)/2,setsar=1","-c:v","libx264","-preset","ultrafast","-pix_fmt","yuv420p","-crf","24","-maxrate","3M","-bufsize","6M","-movflags","+faststart",path)
 var diagnostic captureLogTail
 cmd.Stderr=&diagnostic
 pipe,e:=cmd.StdinPipe();if e!=nil{return e}
 if e=cmd.Start();e!=nil{pipe.Close();return e}
 writeErr:=diagnosticVideoFrames(pipe,dir,meta,frames);_ = pipe.Close()
 if writeErr!=nil{cancel()}
 waitErr:=cmd.Wait()
 if writeErr!=nil{return fmt.Errorf("video source: %w; ffmpeg: %s",writeErr,diagnostic.text())}
 if waitErr!=nil{return fmt.Errorf("video encoding: %w; ffmpeg: %s",waitErr,diagnostic.text())}
 f,e:=os.Open(path);if e!=nil{return e}
 info,e:=f.Stat();if e==nil&&info.Size()==0{e=errors.New("empty video output")};if e==nil{e=f.Sync()};f.Close();if e!=nil{return e}
 return os.Rename(path,filepath.Join(dir,"recording.mp4"))
}
