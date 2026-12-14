package main
import "testing"
func TestDiagnosticDefaultsUseOnlyMatchingIdentity(t *testing.T){
 a:=diagnosticUSBIdentityHash("/sys/devices/a|1a86|55d4|a")
 b:=diagnosticUSBIdentityHash("/sys/devices/b|1a86|55d4|b")
 if a==""||a==b||a!=diagnosticUSBIdentityHash("/sys/devices/c|1a86|55d4|a"){t.Fatal("incorrect stable USB identity hash")}
 rows:=[]diagnosticMetadata{{USBIdentityHash:b,Baud:"9600"},{USBIdentityHash:a,Baud:"2000000"}}
 if baud,_:=chooseDiagnosticBaud(a,"",rows);baud!="2000000"{t.Fatal("history baud",baud)}
 if baud,_:=chooseDiagnosticBaud(a,"921600",rows);baud!="921600"{t.Fatal("current baud",baud)}
 if baud,_:=chooseDiagnosticBaud("","2000000",rows);baud!="115200"{t.Fatal("unknown identity must not inherit baud",baud)}
}
func TestDiagnosticLoginReturnPath(t *testing.T){
 for _,tc:=range []struct{raw,want string}{
 {"/diagnostics?port=%2Fdev%2FttyACM0","/diagnostics?port=%2Fdev%2FttyACM0"},
 {"/diagnostics","/diagnostics"},
 {"//evil.example/diagnostics","/"},
 {"https://evil.example/diagnostics","/"},
 {"/diagnostics?port=../../etc/passwd","/diagnostics"},
 {"/api/diagnostics/download","/"},
 }{if got:=dashboardReturnPath(tc.raw);got!=tc.want{t.Fatalf("%q -> %q want %q",tc.raw,got,tc.want)}}
}
