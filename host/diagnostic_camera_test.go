package main
import "testing"
func TestDiagnosticAutomaticCamera(t *testing.T){
 cams:=[]cameraInfo{{ID:"uvc:video0"},{ID:"depthai:abc123"}}
 if got:=chooseDiagnosticCamera("","",nil);got!=""{t.Fatal("absent camera must be optional")}
 if got:=chooseDiagnosticCamera("","",cams);got!="uvc:video0"{t.Fatal("automatic camera not selected",got)}
 if got:=chooseDiagnosticCamera("","depthai:abc123",cams);got!="depthai:abc123"{t.Fatal("active preview not preferred",got)}
 if got:=chooseDiagnosticCamera("uvc:video0","depthai:abc123",cams);got!="uvc:video0"{t.Fatal("explicit camera not respected",got)}
}
