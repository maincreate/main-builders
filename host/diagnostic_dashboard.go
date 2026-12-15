package main

import (
 "crypto/rand"
 "encoding/hex"
 "encoding/json"
 "errors"
 "net/http"
 "os"
 "path/filepath"
 "sort"
 "time"
)

func listDiagnosticSessions()([]diagnosticMetadata,error){
 rows:=[]diagnosticMetadata{}
 entries,e:=os.ReadDir(diagnosticRoot())
 if os.IsNotExist(e){return rows,nil};if e!=nil{return nil,e}
 for _,entry:=range entries{
  if !entry.IsDir()||!smokeJobPattern.MatchString(entry.Name()){continue}
  meta,e:=diagnosticStatus(entry.Name());if e==nil{rows=append(rows,meta)}
 }
 sort.Slice(rows,func(i,j int)bool{return rows[i].Start.After(rows[j].Start)})
 return rows,nil
}
func diagnosticListFabric(c config,jobID string)(string,error){
 rows,e:=listDiagnosticSessions();if e!=nil{return "",e}
 raw,e:=json.MarshalIndent(rows,"","  ");if e!=nil{return "",e}
 if e=uploadFabricAsset(c,jobID,"diagnostic-sessions.json","application/json",raw);e!=nil{return "",e}
 return "Diagnostic sessions listed",nil
}
func openDiagnosticBundle(id string)(*os.File,error){
 meta,e:=diagnosticStatus(id);if e!=nil{return nil,e}
 if meta.State!="ready"&&meta.State!="partial"{return nil,errors.New("diagnostic bundle not ready")}
 p:=filepath.Join(diagnosticRoot(),id,"support.zip")
 info,e:=os.Lstat(p);if e!=nil{return nil,e};if !info.Mode().IsRegular(){return nil,errors.New("invalid diagnostic archive")}
 return os.Open(p)
}
func dashDiagnostics(w http.ResponseWriter,r *http.Request){
 if r.Method=="GET"{
  if port:=r.URL.Query().Get("port");port!=""{defaults,e:=diagnosticDefaultsForPort(port);if e!=nil{http.Error(w,e.Error(),404);return};dashJSON(w,defaults);return}
  id:=r.URL.Query().Get("id")
  if id!=""{meta,e:=diagnosticStatus(id);if e!=nil{http.Error(w,"Session unavailable",404);return};dashJSON(w,meta);return}
  rows,e:=listDiagnosticSessions();if e!=nil{http.Error(w,"Diagnostic inventory unavailable",503);return};dashJSON(w,rows);return
 }
 if r.Method!="POST"||r.Header.Get("X-MainCreate-Diagnostics")!="1"||!dashboardOriginOK(r){http.Error(w,"Forbidden",403);return}
 var req struct{Action string;ID string;Port string;Baud string;CameraID string `json:"camera_id"`;FPS string;Duration string;Observation string}
 dec:=json.NewDecoder(http.MaxBytesReader(w,r.Body,8192));dec.DisallowUnknownFields()
 if e:=dec.Decode(&req);e!=nil{http.Error(w,"Invalid request",400);return}
 var msg string;var e error
 switch req.Action{
 case "start":
  b:=make([]byte,16);if _,e=rand.Read(b);e!=nil{break};req.ID=hex.EncodeToString(b)
  _=http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90*time.Second))
  msg,e=startDiagnosticSession(req.ID,req.Port,req.Baud,req.CameraID,req.FPS,req.Duration)
 case "stop":msg,e=stopDiagnosticSession(req.ID)
 case "annotate":msg,e=annotateDiagnosticSession(req.ID,req.Observation)
 default:http.Error(w,"Unknown action",400);return
 }
 if e!=nil{http.Error(w,e.Error(),409);return}
 dashJSON(w,map[string]string{"id":req.ID,"message":msg})
}
func dashDiagnosticDownload(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"&&r.Method!="HEAD"{http.Error(w,"Method not allowed",405);return}
 id:=r.URL.Query().Get("id")
 f,e:=openDiagnosticBundle(id);if e!=nil{http.Error(w,"Support bundle unavailable",404);return};defer f.Close()
 stat,e:=f.Stat();if e!=nil{http.Error(w,"Support bundle unavailable",503);return}
 w.Header().Set("Content-Type","application/zip")
 w.Header().Set("Content-Disposition","attachment; filename=\"support-"+id+".zip\"")
 _=http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10*time.Minute))
 http.ServeContent(w,r,"support.zip",stat.ModTime(),f)
}
func dashDiagnosticPage(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 w.Header().Set("Content-Type","text/html; charset=utf-8")
 _,_=w.Write([]byte(diagnosticPageHTML))
}
const diagnosticPageHTML=`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Support bundles · MainCreate</title><style>
:root{color-scheme:light dark;--line:#8492a344;--accent:#27889a}*{box-sizing:border-box}body{font:14px system-ui;margin:0;background:light-dark(#f4f6f8,#10151c);color:light-dark(#18232d,#e2e9ef)}main{max-width:1200px;margin:auto;padding:24px}h1{font-size:22px}h2{font-size:16px;margin:0 0 16px}section{background:light-dark(white,#1a222c);border:1px solid var(--line);border-radius:12px;padding:20px;margin-bottom:16px}a{color:inherit}label{display:block;margin:12px 0}button,select,input{font:inherit;padding:8px 12px;border:1px solid var(--line);border-radius:7px;background:transparent;color:inherit;cursor:pointer}input,select{max-width:95%}button{margin:4px}button:disabled{opacity:.4;cursor:default}small{opacity:.7}article{padding:12px 0;border-bottom:1px solid var(--line)}pre{white-space:pre-wrap;overflow-wrap:anywhere}
</style></head><body><main><a href="/">← Builder dashboard</a><h1>Support bundles</h1><p>Connected cameras are included automatically. Without a camera, serial capture still works. Evidence stays on this Builder.</p>
<section><h2>Start diagnostic session</h2><p id="selectedDevice" role="status"></p><label>USB serial port (optional)<input id="port" placeholder="/dev/ttyACM0" list="ports"></label><datalist id="ports"></datalist><label>Serial baud<input id="baud" value="115200" inputmode="numeric"><small id="baudSource">Default; confirm the device baud rate.</small></label><label>Camera (optional)<select id="camera"><option value="">Automatic (if connected)</option></select></label><label>Camera sample FPS<input id="fps" value="15" inputmode="numeric"></label><label>Maximum duration (seconds)<input id="duration" value="300" inputmode="numeric"></label><button id="start">Start recording</button><p id="message" role="status"></p></section>
<section><h2>Diagnostic sessions</h2><div id="sessions"></div></section></main>
<script>
const el=id=>document.getElementById(id),msg=el('message');
const api=async(body)=>{const r=await fetch('/api/diagnostics',body?{method:'POST',headers:{'Content-Type':'application/json','X-MainCreate-Diagnostics':'1'},body:JSON.stringify(body)}:{});if(!r.ok)throw Error(await r.text());return r.json()};
const act=async(body)=>{try{const x=await api(body);msg.textContent=x.message;await refresh()}catch(e){msg.textContent=e.message}};
el('start').onclick=async()=>{el('start').disabled=true;try{await act({action:'start',port:el('port').value.trim(),baud:el('baud').value.trim(),camera_id:el('camera').value,fps:el('fps').value.trim(),duration:el('duration').value.trim()})}finally{el('start').disabled=false}};
function node(tag,text){const e=document.createElement(tag);e.textContent=text;return e}
async function refresh(){try{const rows=await api();const list=el('sessions');list.replaceChildren();for(const s of rows){const a=document.createElement('article');a.append(node('strong',s.state+' · '+new Date(s.started_at).toLocaleString()),node('p',[s.port,s.camera_id,s.id].filter(Boolean).join(' · ')),node('small',([s.reason,s.camera_warning].filter(Boolean).join(' · '))+' · '+s.frames+' frames · '+Math.round(s.source_bytes/1024)+' KiB'));if(s.state==='recording'){const b=node('button','Stop & package');b.onclick=()=>act({action:'stop',id:s.id});const n=node('button','Add observation');n.onclick=()=>{const observation=prompt('Observation');if(observation)act({action:'annotate',id:s.id,observation})};a.append(b,n)}if(s.state==='ready'||s.state==='partial'){const d=node('a','Download support bundle');d.href='/api/diagnostics/download?id='+encodeURIComponent(s.id);a.append(document.createElement('br'),d)}list.append(a)}if(!rows.length)list.append(node('p','No sessions yet.'))}catch(e){el('sessions').textContent=e.message}}
async function inventory(){try{const r=await fetch('/api/cameras');if(r.ok){const x=await r.json();for(const c of x.cameras||[]){const o=node('option',c.name||c.id);o.value=c.id;el('camera').append(o)}}}catch(e){}try{const r=await fetch('/api/devices');if(r.ok){const x=await r.json();for(const d of Array.isArray(x)?x:[]){const p=d.port||d.path||d.device;if(typeof p==='string'&&p.startsWith('/dev/tty')){const o=node('option','');o.value=p;el('ports').append(o)}}}}catch(e){}}
const selectedPort=new URLSearchParams(location.search).get('port');
let baudEdited=false;el('baud').addEventListener('input',()=>{baudEdited=true;el('baudSource').textContent='Manually selected baud rate'});
let defaultsGeneration=0;
async function prefillDevice(port){
 const generation=++defaultsGeneration;
 if(!port)return;
 el('selectedDevice').textContent='Checking '+port+'…';
 try{
  const r=await fetch('/api/diagnostics?port='+encodeURIComponent(port));if(!r.ok)throw Error(await r.text());const d=await r.json();
  if(generation!==defaultsGeneration||el('port').value.trim()!==port)return;
  el('selectedDevice').textContent=[d.product||d.description,d.port,d.serial_number?'Serial '+d.serial_number:''].filter(Boolean).join(' · ');
  if(!baudEdited){el('baud').value=d.baud;el('baudSource').textContent=d.baud_source}
 }catch(e){if(generation===defaultsGeneration){el('selectedDevice').textContent=e.message;el('baudSource').textContent='Confirm the device and baud rate before recording.'}}
}
el('port').addEventListener('change',()=>{baudEdited=false;prefillDevice(el('port').value.trim())});
if(selectedPort){el('port').value=selectedPort;prefillDevice(selectedPort)}
inventory();refresh();setInterval(refresh,2000);
</script></body></html>`
