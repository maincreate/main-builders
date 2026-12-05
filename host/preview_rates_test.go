package main
import "testing"
func TestPreviewRatePolicy(t *testing.T){
 for _,m:=range []string{"rgb","depth","rgb_depth"}{
  for _,rate:=range previewRates(m){s:=defaultCameraSettings();s.PipelineMode=m;s.PreviewFPS=rate;if !validCameraSettings(s){t.Fatalf("rejected %s %d",m,rate)}}
 }
 s:=defaultCameraSettings();s.PipelineMode="rgb_depth";s.PreviewFPS=30;if validCameraSettings(s){t.Fatal("accepted excessive combined-mode rate")}
 s.PreviewFPS=7;if validCameraSettings(s){t.Fatal("accepted unsupported rate")}
 s.PreviewFPS=0;if !validCameraSettings(s){t.Fatal("legacy settings must remain readable")}
}
