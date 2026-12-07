package main

import (
 "context"
 "os"
 "fmt"
 "strings"
 "time"
)

const toolkitHealthInterval = 8*time.Hour

type toolkitHealthProof struct {
 Family string `json:"family"`
 Version string `json:"version"`
 State string `json:"state"`
 RunnerIdentity string `json:"runnerIdentity"`
 HostVersion string `json:"hostVersion"`
 VerifiedAt string `json:"verifiedAt"`
 Reason string `json:"reason,omitempty"`
}

// Probe the explicit runner-facing contract, never the privileged EIM HOME.
// Missing contracts fail closed; provisioning must create them separately.
func toolkitHealthCheckDue(last, now time.Time) bool {
 return last.IsZero() || now.Before(last) || now.Sub(last)>=toolkitHealthInterval
}

func toolkitReadyOutput(output,release string)bool{
 return strings.HasSuffix(strings.TrimSpace(output),"ESP-IDF v"+release+" ready")
}
func checkToolkitHealth() []toolkitHealthProof {
 proofs:=[]toolkitHealthProof{}
 for _,release:=range []string{"5.5.6","6.1.1"} {
  if _,err:=os.Stat(espVersionPath(release));os.IsNotExist(err){continue}
  proof:=toolkitHealthProof{Family:"esp-idf",Version:release,State:"failed",RunnerIdentity:"maincreate-runner",HostVersion:version}
  launcher:=espRunnerLauncher(release)
  // Refresh the root-owned launcher after an upgrade, without reinstalling SDKs.
  script,err:=espLauncherScript(release)
  if err==nil{err=stageArduinoBinary(launcher,[]byte(script))}
  if err==nil{
   ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
   out,checkErr:=runnerCommand(ctx,runnerDir,launcher,"--health-check");cancel()
   if checkErr!=nil||!toolkitReadyOutput(out,release){err=fmt.Errorf("runner health check failed: %v",checkErr)}
  }
  if err==nil{
   marker,readErr:=os.ReadFile(launcher+".validated")
   if readErr!=nil||strings.TrimSpace(string(marker))!=version{err=validateESPReferenceBuild(release)}
  }
  if err==nil{proof.State="ready"}else{proof.Reason=err.Error();if len(proof.Reason)>500{proof.Reason=proof.Reason[:500]}}
  proof.VerifiedAt=time.Now().UTC().Format(time.RFC3339)
  proofs=append(proofs,proof)
 }
 return proofs
}
func reconcileToolkitHealth(c config,proofs []toolkitHealthProof)error{
 var response struct{Confirmed bool `json:"confirmed"`}
 if err:=post(c.Controller,"/api/agent/toolkits/reconcile",c.Token,map[string]any{"id":c.ID,"hostVersion":version,"proofs":proofs},&response);err!=nil{return err}
 if !response.Confirmed{return fmt.Errorf("GitHub toolkit labels not confirmed")}
 return nil
}
