package main
import("errors";"testing";"time")
func TestCameraReconnectPolicy(t *testing.T){
 first,stall:=cameraWatchdogLimits(true);if first<30*time.Second||stall<=10*time.Second{t.Fatal("SDK recovery window not respected")}
 if !isCameraLinkError(errors.New("X_LINK_ERROR"))||!isCameraLinkError(errors.New("Camera unavailable after rediscovery"))||isCameraLinkError(errors.New("invalid encoder profile")){t.Fatal("incorrect link classification")}
 now:=time.Now()
 if cameraRateReady(30,30,5,5,now,now)||cameraRateReady(30,30,30,5,now,now)||cameraRateReady(30,30,30,30,now.Add(-2*time.Second),now){t.Fatal("false recording readiness")}
 if !cameraRateReady(30,30,30,29.9,now,now){t.Fatal("healthy capture not ready")}
}
