package main

import (
 "strings"
 "testing"
)

func TestRebootRequiresChangedBootIdentity(t *testing.T){
 a:="11111111-1111-1111-1111-111111111111"
 b:="22222222-2222-2222-2222-222222222222"
 if ok,_:=rebootOutcome(a,a);ok{t.Fatal("same boot must not count as reboot")}
 if ok,_:=rebootOutcome(a,"");ok{t.Fatal("missing boot identity must not count")}
 if ok,msg:=rebootOutcome(a,b);!ok||!strings.Contains(msg,b){t.Fatalf("new boot not recognized: %s",msg)}
}
func TestRebootMarkerRejectsUntrustedServiceNames(t *testing.T){
 m:=rebootMarker{JobID:strings.Repeat("a",32),BootID:"11111111-1111-1111-1111-111111111111",RunnerUnit:"actions.runner.example.builder.service"}
 if !validRebootMarker(m){t.Fatal("valid marker rejected")}
 for _,unit:=range []string{"--all","sshd.service","actions.runner.foo/bar.service","actions.runner.foo.service\n"}{
  m.RunnerUnit=unit;if validRebootMarker(m){t.Fatalf("accepted invalid unit %q",unit)}
 }
}
