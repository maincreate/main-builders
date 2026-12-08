package main
import "testing"
func TestSyntheticTouchCommand(t *testing.T){
 got,e:=touchCommand("10","20","30","40","100");if e!=nil||got!="MC1 TOUCH 10 20 30 40 100\n"{t.Fatal(got,e)}
 for _,v:=range []string{"-1","65536","1\nMC1 CANCEL","01","1 2"}{if _,e:=touchCommand(v,"0","1","1","100");e==nil{t.Fatal("accepted",v)}}
 if _,e:=touchCommand("0","0","1","1","29");e==nil{t.Fatal("short duration")}
 if _,e:=touchCommand("0","0","1","1","5001");e==nil{t.Fatal("long duration")}
 if touchResponse("MC1 READY wrong\n","right")||!touchResponse("MC1 READY right\r\n","right"){t.Fatal("handshake")}
 if !touchComplete("MC1 COMPLETE\n")||touchComplete("MC1 ACCEPTED\n"){t.Fatal("completion")}
}
