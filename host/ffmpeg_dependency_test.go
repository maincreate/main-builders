package main
import "testing"
func TestBuilderFFmpegEncoder(t *testing.T){
 for _,tc:=range []struct{output string;want bool}{
  {" V....D libx264              H.264 / AVC",true},
  {" V....D libx264rgb           H.264 / AVC RGB",false},
  {" A..... libx264              invalid",false},
  {"",false},
 }{if got:=hasH264Encoder(tc.output);got!=tc.want{t.Fatalf("encoder check %q = %v",tc.output,got)}}
}
