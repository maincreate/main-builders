package main

import (
 "context"
 "errors"
 "fmt"
 "strings"
 "sync"
 "time"
)

var cameraPackageMu sync.Mutex

func hasH264Encoder(output string)bool{
 for _,line:=range strings.Split(output,"\n"){
  fields:=strings.Fields(line)
  if len(fields)>=2&&len(fields[0])==6&&fields[0][0]=='V'&&fields[1]=="libx264"{return true}
 }
 return false
}
func checkBuilderFFmpeg()error{
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 output,e:=cameraCommand(ctx,cameraFFmpeg,"-hide_banner","-encoders").Output()
 if e!=nil{return fmt.Errorf("FFmpeg unavailable: %w",e)}
 if !hasH264Encoder(string(output)){return errors.New("FFmpeg H.264 encoder libx264 unavailable")}
 return nil
}
// Existing installations are reconciled once at service startup. A failure is
// logged, leaves the host usable and can be retried through sdk.camera.install.
func ensureBuilderFFmpeg()error{
 cameraPackageMu.Lock();defer cameraPackageMu.Unlock()
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Minute);defer cancel()
 return ensureBuilderFFmpegLocked(ctx)
}
func ensureBuilderFFmpegLocked(ctx context.Context)error{
 if checkBuilderFFmpeg()==nil{return nil}
 run:=func(args ...string)error{
  cmd:=cameraCommand(ctx,"/usr/bin/apt-get",args...)
  cmd.Env=append(cmd.Env,"DEBIAN_FRONTEND=noninteractive")
  var tail captureLogTail;cmd.Stderr=&tail;cmd.Stdout=&tail
  if e:=cmd.Run();e!=nil{return cameraProcessError(ctx,"FFmpeg package reconciliation",e,&tail)}
  return nil
 }
 if e:=run("-o","DPkg::Lock::Timeout=120","update");e!=nil{return e}
 if e:=run("-o","DPkg::Lock::Timeout=120","install","-y","ffmpeg");e!=nil{return e}
 return checkBuilderFFmpeg()
}
