package main
import ("testing"; "context")
func TestCameraIDValidation(t *testing.T){
 for _,id:=range []string{"depthai:18443010B17A061300","uvc:video0","uvc:video12"}{
  if !validCameraID(id){t.Errorf("rejected %q",id)}
 }
 for _,id:=range []string{"","/dev/video0","uvc:../../etc/passwd","depthai:foo;id","http://camera","uvc:video999999","uvc:video0\n"}{
  if validCameraID(id){t.Errorf("accepted %q",id)}
 }
}
func TestCameraCommandEnvironment(t *testing.T){
 // A camera subprocess must not inherit controller credentials.
 t.Setenv("MAIN_MCP_TOKEN","test-secret")
 cmd:=cameraCommand(context.Background(),"/usr/bin/ffmpeg","-version")
 for _,v:=range cmd.Env{if v=="MAIN_MCP_TOKEN=test-secret"{t.Fatal("credential inherited")}}
}
