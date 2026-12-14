//go:build linux

package main

import (
 "bytes"
 "strings"
 "syscall"
 "time"
)

// Kernel uevents arrive before userspace udev rules necessarily finish.
// Never trust an event as identity proof: openSerialMode still verifies the
// enrolled USB identity before and after opening and configuring the tty.
type serialTTYEvent struct { action, port string }

func parseSerialTTYEvent(raw []byte) (serialTTYEvent,bool) {
 var action, subsystem, devname string
 for _,field:=range bytes.Split(raw,[]byte{0}) {
  key,value,ok:=strings.Cut(string(field),"=")
  if !ok{continue}
  switch key{case "ACTION":action=value;case "SUBSYSTEM":subsystem=value;case "DEVNAME":devname=value}
 }
 if subsystem!="tty"||(action!="add"&&action!="remove"){return serialTTYEvent{},false}
 if !strings.HasPrefix(devname,"ttyACM")&&!strings.HasPrefix(devname,"ttyUSB"){return serialTTYEvent{},false}
 port:="/dev/"+devname
 if !esp32PortName.MatchString(port){return serialTTYEvent{},false}
 return serialTTYEvent{action,port},true
}

func openSerialUevents() (int,error) {
 fd,err:=syscall.Socket(syscall.AF_NETLINK,syscall.SOCK_DGRAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC,syscall.NETLINK_KOBJECT_UEVENT)
 if err!=nil{return -1,err}
 // PID zero requests a unique socket address, allowing concurrent captures.
 if err=syscall.Bind(fd,&syscall.SockaddrNetlink{Family:syscall.AF_NETLINK,Groups:1});err!=nil{syscall.Close(fd);return -1,err}
 return fd,nil
}

// Bounded drain: uevent floods must not starve high-speed serial data. Only
// kernel-originated messages are accepted. Any dropped notification is covered
// by the timed reconnect and identity check.
func drainSerialUevents(fd int,buf []byte,handle func(serialTTYEvent)) {
 if fd<0{return}
 for i:=0;i<32;i++{
  n,from,err:=syscall.Recvfrom(fd,buf,syscall.MSG_DONTWAIT)
  if err==syscall.EINTR{continue}
  if err!=nil{return}
  sender,ok:=from.(*syscall.SockaddrNetlink)
  if !ok||sender.Pid!=0||n<=0||n>=len(buf){continue}
  if ev,ok:=parseSerialTTYEvent(buf[:n]);ok{handle(ev)}
 }
}

const serialFastRetry=25*time.Millisecond
const serialSlowRetry=100*time.Millisecond
const serialFastWindow=2*time.Second
func serialRetryInterval(now,since time.Time)time.Duration{
 if now.Sub(since)<serialFastWindow{return serialFastRetry}
 return serialSlowRetry
}
