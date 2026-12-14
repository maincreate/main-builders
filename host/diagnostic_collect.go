package main

import (
 "crypto/sha256"
 "encoding/base64"
 "encoding/hex"
 "errors"
 "fmt"
 "io"
 "os"
 "path/filepath"
)

// Only an authorized diagnostic collection job can use the larger bundle
// transport. The normal small-artifact API retains its existing limits.
func collectDiagnosticBundle(c config,jobID,id string)(string,error){
 f,e:=openDiagnosticBundle(id);if e!=nil{return "",e};defer f.Close()
 info,e:=f.Stat();if e!=nil{return "",e}
 size:=info.Size();if size<1||size>1024*1024*1024{return "",errors.New("support bundle exceeds remote transfer limit; download locally")}
 var begin struct{Asset struct{ID string};MaxChunkBytes int}
 common:=map[string]any{"id":c.ID,"job_id":jobID,"action":"begin","name":"support.zip","mime":"application/zip","size":size}
 if e=post(c.Controller,"/api/agent/assets",c.Token,common,&begin);e!=nil{return "",e}
 if begin.Asset.ID==""||begin.MaxChunkBytes<1||begin.MaxChunkBytes>512*1024{return "",errors.New("invalid diagnostic upload metadata")}
 buf:=make([]byte,begin.MaxChunkBytes)
 hash:=sha256.New()
 for offset:=int64(0);offset<size;{
  want:=int64(len(buf));if remaining:=size-offset;remaining<want{want=remaining}
  n,e:=io.ReadFull(f,buf[:int(want)]);if e!=nil{return "",e}
  data:=buf[:n];_,_=hash.Write(data)
  chunk:=map[string]any{"id":c.ID,"job_id":jobID,"action":"chunk","asset_id":begin.Asset.ID,"offset":offset,"content_base64":base64.StdEncoding.EncodeToString(data)}
  if e=post(c.Controller,"/api/agent/assets",c.Token,chunk,nil);e!=nil{return "",fmt.Errorf("bundle remains local; upload failed at byte %d: %w",offset,e)}
  offset+=int64(n)
 }
 digest:=hex.EncodeToString(hash.Sum(nil))
 finish:=map[string]any{"id":c.ID,"job_id":jobID,"action":"finish","asset_id":begin.Asset.ID,"sha256":digest}
 if e=post(c.Controller,"/api/agent/assets",c.Token,finish,nil);e!=nil{return "",e}
 // Only acknowledge a completed, checksum-verified Platform transfer. A
 // failed upload never makes local evidence eligible for automatic removal.
 if e=os.WriteFile(filepath.Join(diagnosticRoot(),id,".collected"),[]byte(digest+"\n"),0600);e!=nil{return "Bundle uploaded and verified; local retention marker could not be saved",nil}
 return "Support bundle uploaded and SHA-256 verified; local copy retained",nil
}
