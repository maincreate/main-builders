package main
import (
 "context"
 "crypto/ecdsa"
 "crypto/elliptic"
 "crypto/rand"
 "crypto/tls"
 "crypto/subtle"
 "crypto/x509"
 "crypto/x509/pkix"
 "encoding/hex"
 "encoding/pem"
 "html"
 "math/big"
 "net"
 "net/http"
 "net/url"
 "os"
 "os/exec"
 "os/user"
 "path/filepath"
 "regexp"
 "strconv"
 "strings"
 "sync"
 "time"
)
var dashboardHealth struct{sync.Mutex; status,address,message string}
func setDashboardHealth(status,address,message string){dashboardHealth.Lock();defer dashboardHealth.Unlock();dashboardHealth.status=status;dashboardHealth.address=address;dashboardHealth.message=message}
func dashboardReport()map[string]string{dashboardHealth.Lock();defer dashboardHealth.Unlock();return map[string]string{"status":dashboardHealth.status,"address":dashboardHealth.address,"error":dashboardHealth.message}}
var accountPattern=regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_.-]{0,63}$")
// Use the system libpam directly from the fixed system interpreter. The
// password is supplied via stdin, never via argv or environment.
func authenticateLinux(ctx context.Context,name,password string)bool{
 if !accountPattern.MatchString(name)||len(password)==0||len(password)>1024||strings.ContainsAny(password,"\x00\r\n"){return false}
 u,e:=user.Lookup(name);if e!=nil{return false};uid,e:=strconv.Atoi(u.Uid);if e!=nil||uid<1000||uid>=65534{return false}
 ctx,cancel:=context.WithTimeout(ctx,8*time.Second);defer cancel()
 cmd:=exec.CommandContext(ctx,"/usr/bin/python3","-I","-c",pamDashboardScript,name)
 cmd.Env=[]string{"PATH=/usr/bin:/bin","LANG=C","HOME=/nonexistent"};cmd.Stdin=strings.NewReader(password)
 return cmd.Run()==nil
}
const pamDashboardScript=`
import ctypes as c, sys
pam=c.CDLL("libpam.so.0")
libc=c.CDLL("libc.so.6")
libc.calloc.argtypes=[c.c_size_t,c.c_size_t]
libc.calloc.restype=c.c_void_p
libc.strdup.argtypes=[c.c_char_p]
libc.strdup.restype=c.c_void_p
libc.free.argtypes=[c.c_void_p]
class Message(c.Structure):
    _fields_=[("style",c.c_int),("msg",c.c_char_p)]
class Response(c.Structure):
    _fields_=[("resp",c.c_void_p),("retcode",c.c_int)]
Conv=c.CFUNCTYPE(c.c_int,c.c_int,c.POINTER(c.POINTER(Message)),c.POINTER(c.POINTER(Response)),c.c_void_p)
name=sys.argv[1].encode()
password=sys.stdin.buffer.read(4097)
if not password or len(password)>4096: sys.exit(1)
@Conv
def conversation(n,m,out,appdata):
    if n<1 or n>32: return 19
    raw=libc.calloc(n,c.sizeof(Response))
    if not raw: return 5
    responses=c.cast(raw,c.POINTER(Response))
    for i in range(n):
        style=m[i].contents.style
        if style in (1,2):
            responses[i].resp=libc.strdup(password if style==1 else name)
            if responses[i].resp: continue
        elif style in (3,4): continue
        for j in range(i): libc.free(responses[j].resp)
        libc.free(raw)
        return 19
    out[0]=responses
    return 0
class PamConv(c.Structure):
    _fields_=[("conv",Conv),("data",c.c_void_p)]
conv=PamConv(conversation,None)
handle=c.c_void_p()
pam.pam_start.argtypes=[c.c_char_p,c.c_char_p,c.POINTER(PamConv),c.POINTER(c.c_void_p)]
for f in (pam.pam_authenticate,pam.pam_acct_mgmt,pam.pam_end): f.argtypes=[c.c_void_p,c.c_int]
# Debian's login PAM policy checks credentials and account validity.
rc=pam.pam_start(b"login",name,c.byref(conv),c.byref(handle))
if rc==0:
    rc=pam.pam_authenticate(handle,0)
    if rc==0: rc=pam.pam_acct_mgmt(handle,0)
    pam.pam_end(handle,rc)
sys.exit(0 if rc==0 else 1)
`
func dashboardTLS()(tls.Certificate,error){
 certPath:=filepath.Join(dataDir,"dashboard-cert.pem");keyPath:=filepath.Join(dataDir,"dashboard-tls-key.pem")
 if pair,e:=tls.LoadX509KeyPair(certPath,keyPath);e==nil&&len(pair.Certificate)>0{if c,e:=x509.ParseCertificate(pair.Certificate[0]);e==nil&&time.Until(c.NotAfter)>24*time.Hour{return pair,nil}}
 key,e:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader);if e!=nil{return tls.Certificate{},e}
 serial,e:=rand.Int(rand.Reader,new(big.Int).Lsh(big.NewInt(1),128));if e!=nil{return tls.Certificate{},e}
 host:=hostname();now:=time.Now()
 t:=x509.Certificate{SerialNumber:serial,Subject:pkix.Name{CommonName:host},NotBefore:now.Add(-time.Hour),NotAfter:now.Add(365*24*time.Hour),KeyUsage:x509.KeyUsageDigitalSignature,ExtKeyUsage:[]x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},DNSNames:[]string{host,host+".local","localhost"},IPAddresses:[]net.IP{net.ParseIP("127.0.0.1")}}
 if !strings.Contains(host,"."){t.DNSNames=append(t.DNSNames,host+".home.ayusohaylock.com")}
 ifs,_:=net.InterfaceAddrs();for _,a:=range ifs{if ip,_,e:=net.ParseCIDR(a.String());e==nil{t.IPAddresses=append(t.IPAddresses,ip)}}
 der,e:=x509.CreateCertificate(rand.Reader,&t,&t,&key.PublicKey,key);if e!=nil{return tls.Certificate{},e}
 kb,e:=x509.MarshalPKCS8PrivateKey(key);if e!=nil{return tls.Certificate{},e}
 cb:=pem.EncodeToMemory(&pem.Block{Type:"CERTIFICATE",Bytes:der});pk:=pem.EncodeToMemory(&pem.Block{Type:"PRIVATE KEY",Bytes:kb})
 if e=os.WriteFile(keyPath,pk,0600);e!=nil{return tls.Certificate{},e};if e=os.WriteFile(certPath,cb,0644);e!=nil{return tls.Certificate{},e};return tls.X509KeyPair(cb,pk)
}
// Browsers can send Origin: null for form posts with no-referrer policy.
// Require a random same-site login nonce in addition to rejecting explicit cross-site origins.
func dashboardOriginOK(r *http.Request)bool{
 if r.Header.Get("Sec-Fetch-Site")=="cross-site"{return false}
 origin:=r.Header.Get("Origin")
 if origin==""||origin=="null"{return r.Header.Get("Sec-Fetch-Site")=="same-origin"}
 u,e:=url.Parse(origin);return e==nil&&u.Scheme=="https"&&strings.EqualFold(u.Host,r.Host)&&u.Path==""&&u.RawQuery==""&&u.User==nil&&u.Fragment==""
}
func loginNonce(w http.ResponseWriter)string{
 raw:=make([]byte,32);if _,e:=rand.Read(raw);e!=nil{return ""}
 nonce:=hex.EncodeToString(raw)
 http.SetCookie(w,&http.Cookie{Name:"__Host-maincreate_login",Value:nonce,Path:"/",Secure:true,HttpOnly:true,SameSite:http.SameSiteStrictMode,MaxAge:600})
 return nonce
}
type dashSession struct{expires time.Time}
type dashAttempt struct{count int;until time.Time}
func dashboardAuth(next http.Handler, verify func(context.Context,string,string)bool)http.Handler{
 var mu sync.Mutex; sessions:=map[string]dashSession{};attempts:=map[string]dashAttempt{};var global dashAttempt
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("Cache-Control","no-store");w.Header().Set("X-Content-Type-Options","nosniff");w.Header().Set("X-Frame-Options","DENY");w.Header().Set("Referrer-Policy","same-origin");w.Header().Set("Content-Security-Policy","default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' blob:; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
  if r.TLS==nil{http.Error(w,"HTTPS required",403);return}
  now:=time.Now();cookie,_:=r.Cookie("maincreate_builder");token:="";if cookie!=nil{token=cookie.Value}
  mu.Lock();for k,v:=range sessions{if now.After(v.expires){delete(sessions,k)}};_,ok:=sessions[token];mu.Unlock()
  if r.URL.Path=="/login"{
   if r.Method=="GET"{destination:=dashboardReturnPath(r.URL.Query().Get("next"));if ok{http.Redirect(w,r,destination,303);return};renderDashboardLogin(w,"",destination);return}
   if r.Method!="POST"{http.Error(w,"Method not allowed",405);return}
   if !dashboardOriginOK(r){http.Error(w,"Origin rejected",403);return}
   r.Body=http.MaxBytesReader(w,r.Body,4096);if e:=r.ParseForm();e!=nil{http.Error(w,"Invalid login",400);return}
   nonce,e:=r.Cookie("__Host-maincreate_login");if e!=nil||len(nonce.Value)!=64||subtle.ConstantTimeCompare([]byte(nonce.Value),[]byte(r.FormValue("csrf")))!=1{http.Error(w,"Login expired; reload the login page",403);return}
   ip,_,_:=net.SplitHostPort(r.RemoteAddr);mu.Lock();for k,v:=range attempts{if now.After(v.until){delete(attempts,k)}};a:=attempts[ip];if now.After(a.until){a=dashAttempt{0,now.Add(time.Minute)}};if now.After(global.until){global=dashAttempt{0,now.Add(time.Minute)}};if a.count>=5||global.count>=30{mu.Unlock();http.Error(w,"Too many login attempts",429);return};a.count++;global.count++;attempts[ip]=a;mu.Unlock()
   if !verify(r.Context(),r.FormValue("username"),r.FormValue("password")){renderDashboardLogin(w,"Invalid username or password.",dashboardReturnPath(r.FormValue("next")));return}
   raw:=make([]byte,32);if _,e:=rand.Read(raw);e!=nil{http.Error(w,"Session unavailable",503);return};newToken:=hex.EncodeToString(raw)
   mu.Lock();if len(sessions)>=256{mu.Unlock();http.Error(w,"Session limit reached",503);return};delete(sessions,token);sessions[newToken]=dashSession{now.Add(8*time.Hour)};mu.Unlock()
   http.SetCookie(w,&http.Cookie{Name:"maincreate_builder",Value:newToken,Path:"/",Secure:true,HttpOnly:true,SameSite:http.SameSiteStrictMode,MaxAge:28800});http.Redirect(w,r,dashboardReturnPath(r.FormValue("next")),303);return
  }
  if !ok{if strings.HasPrefix(r.URL.Path,"/api/"){http.Error(w,"Sign in required",401)}else{destination:=dashboardReturnPath(r.URL.RequestURI());login:="/login";if destination!="/"{login+="?"+url.Values{"next":[]string{destination}}.Encode()};http.Redirect(w,r,login,303)};return}
  if r.Method!="GET"&&r.Method!="HEAD"&&!dashboardOriginOK(r){http.Error(w,"Origin rejected",403);return}
  if r.URL.Path=="/logout"&&r.Method=="POST"{mu.Lock();delete(sessions,token);mu.Unlock();http.SetCookie(w,&http.Cookie{Name:"maincreate_builder",Path:"/",Secure:true,HttpOnly:true,SameSite:http.SameSiteStrictMode,MaxAge:-1});http.Redirect(w,r,"/login",303);return}
  next.ServeHTTP(w,r)
 })
}
// Only known local UI destinations may survive authentication.
func dashboardReturnPath(raw string)string{
 u,e:=url.Parse(raw);if e!=nil||u.IsAbs()||u.Host!=""||u.User!=nil||u.Fragment!=""||u.Path!="/diagnostics"{return "/"}
 if port:=u.Query().Get("port");esp32PortName.MatchString(port){return "/diagnostics?"+url.Values{"port":[]string{port}}.Encode()}
 return "/diagnostics"
}
func renderDashboardLogin(w http.ResponseWriter,msg,next string){
 nonce:=loginNonce(w);if nonce==""{http.Error(w,"Login unavailable",503);return}
 w.Header().Set("Content-Type","text/html; charset=utf-8")
 if msg!=""{w.WriteHeader(401)}
 _,_=w.Write([]byte(strings.Replace(strings.Replace(loginHTML,"{{CSRF}}",nonce,1),"{{NEXT}}",html.EscapeString(next),1)))
 if msg!=""{_,_=w.Write([]byte("<p role='alert'>Invalid username or password.</p>"))}
}
const loginHTML=`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>MainCreate Builder Sign In</title><style>:root{color-scheme:light dark}body{font:16px system-ui;max-width:390px;margin:12vh auto;padding:24px}h1{font-size:25px}label,input,button{display:block;width:100%;box-sizing:border-box}label{margin-top:18px}input,button{padding:12px;margin-top:6px;border:1px solid #888;border-radius:8px;font:inherit}button{margin-top:24px;background:#27889a;color:white;border:0}small{opacity:.7}</style><h1>Main{Create} · Builder</h1><p>Sign in with your Linux account.</p><form action="/login" method="post"><input type="hidden" name="csrf" value="{{CSRF}}"><input type="hidden" name="next" value="{{NEXT}}"><label for="u">Username</label><input id="u" name="username" autocomplete="username" required><label for="p">Password</label><input id="p" name="password" type="password" autocomplete="current-password" required><button>Sign in</button></form><small>Credentials are verified locally on this builder.</small>`
