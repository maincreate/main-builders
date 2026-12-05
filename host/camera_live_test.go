package main
import("bytes";"image";"image/jpeg";"testing")
func TestLiveSampleSheet(t *testing.T){
 var b bytes.Buffer
 if e:=jpeg.Encode(&b,image.NewRGBA(image.Rect(0,0,128,72)),nil);e!=nil{t.Fatal(e)}
 frames:=[]liveSample{{Frame:b.Bytes()},{Frame:b.Bytes()},{Frame:b.Bytes()},{Frame:b.Bytes()}}
 data,e:=liveSampleSheet(frames);if e!=nil{t.Fatal(e)}
 cfg,e:=jpeg.DecodeConfig(bytes.NewReader(data));if e!=nil||cfg.Width!=1280||cfg.Height!=720{t.Fatalf("sheet dimensions: %v %v",cfg,e)}
 if _,e=liveSampleSheet(nil);e==nil{t.Fatal("accepted empty sample")}
}
