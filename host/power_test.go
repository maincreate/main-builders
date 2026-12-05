package main
import("strings";"testing")
func TestPowerConfigRoundTrip(t *testing.T){
 original:="# user config\n[pi5]\narm_boost=1\n"
 high,e:=powerConfigEdit(original,"high");if e!=nil||!strings.HasSuffix(high,powerOverride){t.Fatalf("high %q %v",high,e)}
 again,e:=powerConfigEdit(high,"high");if e!=nil||again!=high{t.Fatal("not idempotent")}
 restored,e:=powerConfigEdit(high,"auto");if e!=nil||restored!=original{t.Fatal("did not preserve original")}
 if _,e=powerConfigEdit(high+"[all]\n","auto");e==nil{t.Fatal("accepted modified managed block")}
 if _,e=powerConfigEdit(original,"unlimited");e==nil{t.Fatal("accepted unsupported mode")}
}
