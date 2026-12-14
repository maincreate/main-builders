//go:build linux

package main

import (
 "testing"
 "time"
)

func TestParseSerialTTYEvent(t *testing.T){
 for _,tc:=range []struct{message,action,port string;valid bool}{
  {"add@/devices/usb/tty/ttyACM0\x00ACTION=add\x00SUBSYSTEM=tty\x00DEVNAME=ttyACM0\x00","add","/dev/ttyACM0",true},
  {"remove@/devices/usb/tty/ttyUSB1\x00DEVNAME=ttyUSB1\x00SUBSYSTEM=tty\x00ACTION=remove\x00","remove","/dev/ttyUSB1",true},
  {"ACTION=change\x00SUBSYSTEM=tty\x00DEVNAME=ttyUSB1\x00","","",false},
  {"ACTION=add\x00SUBSYSTEM=usb\x00DEVNAME=ttyACM0\x00","","",false},
  {"ACTION=add\x00SUBSYSTEM=tty\x00DEVNAME=../../ttyACM0\x00","","",false},
  {"ACTION=add\x00SUBSYSTEM=tty\x00DEVNAME=ttyACM0/other\x00","","",false},
  {"ACTION=add\x00SUBSYSTEM=tty\x00","","",false},
 }{
  event,ok:=parseSerialTTYEvent([]byte(tc.message))
  if ok!=tc.valid||(ok&&(event.action!=tc.action||event.port!=tc.port)){t.Fatalf("parse %q: got %+v %v",tc.message,event,ok)}
 }
}

func TestSerialReconnectRetryPolicy(t *testing.T){
 start:=time.Now()
 for _,tc:=range []struct{elapsed,want time.Duration}{
  {0,25*time.Millisecond},
  {time.Second,25*time.Millisecond},
  {2*time.Second-time.Nanosecond,25*time.Millisecond},
  {2*time.Second,100*time.Millisecond},
  {time.Minute,100*time.Millisecond},
 }{
  if got:=serialRetryInterval(start.Add(tc.elapsed),start);got!=tc.want{t.Fatalf("retry at %s: %s, want %s",tc.elapsed,got,tc.want)}
 }
 // A new tty add notification opens a fresh fast retry window even after
 // a long disconnection.
 add:=start.Add(time.Hour)
 if got:=serialRetryInterval(add,add);got!=25*time.Millisecond{t.Fatal("add did not reset fast retry")}
}
