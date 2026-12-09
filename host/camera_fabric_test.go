package main

import (
 "context"
 "encoding/json"
 "errors"
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
)

func TestCameraProcessErrorPreservesSDKDiagnostics(t *testing.T) {
 var tail captureLogTail
 _,_ = tail.Write([]byte(strings.Repeat("x",32768)+"\nRuntimeError: camera unavailable\n"))
 cause:=errors.New("exit status 1")
 err:=cameraProcessError(context.Background(),"camera capture failed",cause,&tail)
 if !errors.Is(err,cause)||!strings.Contains(err.Error(),"RuntimeError: camera unavailable"){t.Fatalf("missing process diagnostics: %v",err)}
 if len(err.Error())>8192{t.Fatal("unbounded camera diagnostics")}
 ctx,cancel:=context.WithCancel(context.Background());cancel()
 if err:=cameraProcessError(ctx,"camera capture failed",cause,&tail);!errors.Is(err,context.Canceled){t.Fatalf("missing cancellation: %v",err)}
}

func TestCameraSettingsCapabilitiesReachValidatedHandler(t *testing.T) {
 for _,capability:=range []string{"camera.settings.get","camera.settings.set"} {
  t.Run(capability,func(t *testing.T){
   var completed map[string]any
   server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
    if r.URL.Path!="/api/agent/jobs/complete"{t.Errorf("unexpected endpoint %s",r.URL.Path);w.WriteHeader(404);return}
    if err:=json.NewDecoder(r.Body).Decode(&completed);err!=nil{t.Error(err)}
    _=json.NewEncoder(w).Encode(map[string]any{"ok":true})
   }))
   defer server.Close()
   c:=config{ID:"test-host",Token:"test-token",Controller:server.URL}
   j:=fabricJob{ID:"test-job",Steps:[]fabricStep{{Capability:capability}}}
   j.Parameters.CameraID="invalid"
   j.Parameters.Mode="auto";j.Parameters.Exposure="2500";j.Parameters.ISO="100";j.Parameters.Compensation="0"
   if err:=executeFabricJob(c,j);err!=nil{t.Fatal(err)}
   log,_:=completed["logs"].(string)
   if completed["success"]!=false||!strings.Contains(log,"DepthAI cameras only"){t.Fatalf("expected camera validation, got %v",completed)}
  })
 }
}
