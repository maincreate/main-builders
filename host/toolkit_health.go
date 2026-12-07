package main

import (
 "context"
 "os"
 "os/exec"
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
}

// Probe the explicit runner-facing contract, never the privileged EIM HOME.
// Missing contracts fail closed; provisioning must create them separately.
func toolkitHealthCheckDue(last, now time.Time) bool {
 return last.IsZero() || now.Before(last) || now.Sub(last)>=toolkitHealthInterval
}

func checkToolkitHealth() []toolkitHealthProof {
 proofs:=[]toolkitHealthProof{}
 for _,release:=range []string{"5.5.6","6.1.1"} {
  if _,err:=os.Stat(espVersionPath(release));err!=nil{continue}
  proof:=toolkitHealthProof{Family:"esp-idf",Version:release,State:"failed",RunnerIdentity:"maincreate-runner",HostVersion:version}
  launcher:=espRunnerLauncher(release)
  marker,err:=os.ReadFile(launcher+".validated")
  if err!=nil||strings.TrimSpace(string(marker))!=version{proof.VerifiedAt=time.Now().UTC().Format(time.RFC3339);proofs=append(proofs,proof);continue}
  // This fixed, root-provisioned launcher must support a lightweight check
  // and must never run project code as root.
  ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
  cmd:=exec.CommandContext(ctx,"runuser","-u","maincreate-runner","--",launcher,"--health-check")
  cmd.Dir=runnerDir
  cmd.Env=[]string{"PATH=/usr/bin:/bin","HOME=/var/lib/maincreate-runner","LANG=C"}
  var output eimTail
  cmd.Stdout=&output;cmd.Stderr=&output
  if err:=cmd.Run();err==nil&&strings.HasSuffix(strings.TrimSpace(string(output.content)),"ESP-IDF v"+release+" ready") {proof.State="ready"}
  cancel()
  proof.VerifiedAt=time.Now().UTC().Format(time.RFC3339)
  proofs=append(proofs,proof)
 }
 return proofs
}
