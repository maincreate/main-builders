package main

import (
 "context"
 "fmt"
 "os"
 "os/exec"
 "path/filepath"
 "strings"
 "time"
)

// The SDK source stays root-managed. Runner-owned Python/tools state is
// version scoped and must never be consumed by a privileged Host Service job.
func espRunnerLauncher(release string) string {
 if !espVersionSupported(release){return ""}
 return filepath.Join(espVersionPath(release),"bin","maincreate-build")
}

func espLauncherScript(release string) (string,error) {
 if !espVersionSupported(release){return "",fmt.Errorf("unsupported ESP-IDF release")}
 return fmt.Sprintf(`#!/bin/bash
set -eo pipefail
if [ "$(id -un)" != maincreate-runner ]; then
  echo "This launcher requires maincreate-runner" >&2; exit 1
fi
export HOME=/var/lib/maincreate-runner
export IDF_TOOLS_PATH="$HOME/toolkits/esp-idf/%s"
unset IDF_PATH IDF_PYTHON_ENV_PATH
source /opt/maincreate/toolkits/esp-idf/%s/v%s/esp-idf/export.sh >&2
version="$(idf.py --version)"
test "$version" = "ESP-IDF v%s"
if [ "${1:-}" = "--health-check" ]; then
  for tool in cc cmake ninja riscv32-esp-elf-gcc; do command -v "$tool" >/dev/null; done
  if command -v xtensa-esp-elf-gcc >/dev/null; then xtensa-esp-elf-gcc --version >/dev/null; else xtensa-esp32s3-elf-gcc --version >/dev/null; fi
  printf 'ESP-IDF v%s ready\n'
  exit 0
fi
# Enable compiler-object reuse only when ccache is already installed.
# This state is runner-owned, scoped by SDK release, and never read by root.
if [ "${1:-}" = "build" ] && command -v ccache >/dev/null 2>&1; then
  export CCACHE_DIR="$IDF_TOOLS_PATH/ccache"
  export CCACHE_MAXSIZE=1G
  mkdir -p "$CCACHE_DIR"
  exec idf.py --ccache "$@"
fi
exec idf.py "$@"
`,release,release,release,release,release),nil
}

func runnerCommand(ctx context.Context,dir string,args ...string) (string,error) {
 cmd:=exec.CommandContext(ctx,"runuser",append([]string{"-u","maincreate-runner","--"},args...)...)
 cmd.Dir=dir
 cmd.Env=[]string{"PATH=/usr/bin:/bin","HOME=/var/lib/maincreate-runner","LANG=C"}
 cmd.WaitDelay=5*time.Second
 var output eimTail
 cmd.Stdout=&output;cmd.Stderr=&output
 err:=cmd.Run()
 return strings.TrimSpace(string(output.content)),err
}

// Install only through the explicit toolkit installation operation, not
// through arbitrary repository jobs or periodic health checks.
func provisionESPBuildLauncher(release string) error {
 launcher:=espRunnerLauncher(release)
 if launcher==""{return fmt.Errorf("unsupported ESP-IDF release")}
 marker:=launcher+".validated"
 if err:=os.Remove(marker);err!=nil&&!os.IsNotExist(err){return err}
 sdk:=filepath.Join(espVersionPath(release),"v"+release,"esp-idf")
 if _,err:=os.Stat(filepath.Join(sdk,"install.sh"));err!=nil{return err}
 // Repair the dedicated runner home itself, not the private service directory.
 if err:=runCmd("","","install","-d","-m","0700","-o","maincreate-runner","-g","maincreate-runner","/var/lib/maincreate-runner");err!=nil{return err}
 ctx,cancel:=context.WithTimeout(context.Background(),50*time.Minute);defer cancel()
 tools:="/var/lib/maincreate-runner/toolkits/esp-idf/"+release
 out,err:=runnerCommand(ctx,"/var/lib/maincreate-runner","/usr/bin/env","IDF_TOOLS_PATH="+tools,"/bin/bash",filepath.Join(sdk,"install.sh"),"all")
 if err!=nil{return fmt.Errorf("runner toolkit provisioning failed: %w: %s",err,out)}
 script,err:=espLauncherScript(release);if err!=nil{return err}
 if err=stageArduinoBinary(launcher,[]byte(script));err!=nil{return err}
 out,err=runnerCommand(ctx,"/var/lib/maincreate-runner",launcher,"--health-check")
 if err!=nil||!toolkitReadyOutput(out,release){return fmt.Errorf("runner toolkit health failed: %v: %s",err,out)}
 return validateESPReferenceBuild(release)
}

func validateESPReferenceBuild(release string) error {
 launcher:=espRunnerLauncher(release)
 sdk:=filepath.Join(espVersionPath(release),"v"+release,"esp-idf")
 marker:=launcher+".validated"
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Minute);defer cancel()
 // Reference build in a runner-owned temporary checkout. Do not build as root.
 out,err:=runnerCommand(ctx,"/var/lib/maincreate-runner","/bin/bash","-c",`set -eu
d="$(mktemp -d)"
trap 'rm -rf -- "$d"' EXIT
cp -R "$1/examples/get-started/hello_world/." "$d/"
cd "$d"
"$2" set-target esp32s3
"$2" build
test -s build/hello_world.bin
if [ "$3" = "6.1.1" ]; then
  "$2" set-target esp32p4
  "$2" build
  test -s build/hello_world.bin
fi
`,"maincreate-reference",sdk,launcher,release)
 if err!=nil{return fmt.Errorf("runner reference build failed: %w: %s",err,out)}
 return os.WriteFile(marker,[]byte(version+"\n"),0644)
}
