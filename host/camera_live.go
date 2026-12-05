package main

import (
 "bytes"
 "encoding/json"
 "errors"
 "fmt"
 "image"
 "image/jpeg"
 "time"
)

// A live-only observation never opens a camera or prolongs its preview.
type liveSample struct{Frame []byte;At time.Time;Mode string}
func sampleLiveCamera(c config,jobID,id string,count int)(string,error){
 if !validCameraID(id)||count<1||count>4{return "",errors.New("Invalid live camera sample request")}
 cameraView.Lock()
 if cameraView.mode!="preview"||!cameraView.livePreview||cameraView.stopRequested||cameraView.id!=id{cameraView.Unlock();return "",errors.New("No active live preview for this camera; start preview in the builder dashboard")}
 session:=cameraView.previewSession
 cameraView.captureConsumers++
 cameraView.Unlock()
 defer func(){cameraView.Lock();cameraView.captureConsumers--;if cameraView.captureConsumers==0&&cameraView.stopRequested&&cameraView.cancel!=nil{cameraView.cancel()};cameraView.Unlock()}()
 started:=time.Now();deadline:=started.Add(8*time.Second);next:=started;var samples []liveSample
 for len(samples)<count&&time.Now().Before(deadline){
  cameraView.Lock()
  active:=cameraView.mode=="preview"&&cameraView.livePreview&&!cameraView.stopRequested&&cameraView.id==id&&cameraView.previewSession==session
  if active&&!cameraView.frameAt.Before(next)&&time.Since(cameraView.frameAt)<time.Second&&len(cameraView.frame)>4{
   samples=append(samples,liveSample{append([]byte(nil),cameraView.frame...),cameraView.frameAt,cameraView.pipelineMode})
   next=cameraView.frameAt.Add(500*time.Millisecond)
  }
  cameraView.Unlock()
  if !active{return "",errors.New("Live preview ended")}
  if len(samples)<count{time.Sleep(50*time.Millisecond)}
 }
 if len(samples)!=count{return "",errors.New("Live preview did not deliver enough fresh frames")}
 sheet,e:=liveSampleSheet(samples);if e!=nil{return "",e}
 if e=uploadFabricAsset(c,jobID,"live-sample.jpg","image/jpeg",sheet);e!=nil{return "",e}
 times:=make([]time.Time,len(samples));modes:=make([]string,len(samples));for i,s:=range samples{times[i]=s.At.UTC();modes[i]=s.Mode}
 report,_:=json.Marshal(map[string]any{"camera_id":id,"source":"active_live_preview","frame_count":count,"timestamps":times,"pipeline_modes":modes,"layout":"row-major, 2 columns when multiple frames","minimum_interval_ms":500})
 if e=uploadFabricAsset(c,jobID,"live-sample.json","application/json",report);e!=nil{return "",e}
 return fmt.Sprintf("Observed %d fresh frame(s) from active live preview",count),nil
}
func liveSampleSheet(samples []liveSample)([]byte,error){
 if len(samples)<1||len(samples)>4{return nil,errors.New("Invalid sample count")}
 if len(samples)==1{return samples[0].Frame,nil}
 const w,h=640,360
 sheet:=image.NewRGBA(image.Rect(0,0,2*w,((len(samples)+1)/2)*h))
 for i,s:=range samples{
  cfg,e:=jpeg.DecodeConfig(bytes.NewReader(s.Frame));if e!=nil||cfg.Width<1||cfg.Height<1||cfg.Width>4096||cfg.Height>4096{return nil,errors.New("Invalid JPEG dimensions")}
  src,e:=jpeg.Decode(bytes.NewReader(s.Frame));if e!=nil{return nil,e}
  b:=src.Bounds();tw,th:=w,h;if b.Dx()*h>b.Dy()*w{th=b.Dy()*w/b.Dx()}else{tw=b.Dx()*h/b.Dy()};if tw<1||th<1{return nil,errors.New("Invalid image aspect")}
  ox,oy:=(i%2)*w+(w-tw)/2,(i/2)*h+(h-th)/2
  for y:=0;y<th;y++{for x:=0;x<tw;x++{sheet.Set(ox+x,oy+y,src.At(b.Min.X+x*b.Dx()/tw,b.Min.Y+y*b.Dy()/th))}}
 }
 var out bytes.Buffer
 if e:=jpeg.Encode(&out,sheet,&jpeg.Options{Quality:85});e!=nil{return nil,e}
 return out.Bytes(),nil
}
