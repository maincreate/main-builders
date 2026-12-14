//go:build linux

package main

import "testing"

func TestSerialCandidateFollowsStableIdentity(t *testing.T){
 original:="/sys/devices/usb1/1-1|1a86|55d4|device-A"
 moved:=serialCandidate{"/dev/ttyACM3","/sys/devices/usb2/2-2|1a86|55d4|device-A"}
 wrong:=serialCandidate{"/dev/ttyACM0","/sys/devices/usb1/1-1|1a86|55d4|device-B"}
 got,e:=selectSerialCandidate(original,[]serialCandidate{wrong,moved});if e!=nil||got!=moved{t.Fatalf("did not follow device: %+v %v",got,e)}
 if _,e=selectSerialCandidate(original,[]serialCandidate{wrong});e==nil{t.Fatal("accepted different hardware")}
 duplicate:=serialCandidate{"/dev/ttyACM2","/sys/devices/usb2/2-3|1a86|55d4|device-A"}
 if _,e=selectSerialCandidate(original,[]serialCandidate{moved,duplicate});e==nil{t.Fatal("ambiguous identity accepted")}
 if _,e=selectSerialCandidate("/sys/devices/usb1/1-1|1a86|55d4|",[]serialCandidate{moved});e==nil{t.Fatal("missing serial accepted")}
}
