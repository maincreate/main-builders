package main
import("context";"net/http";"net/http/httptest";"strings";"testing")
func TestDashboardAuth(t *testing.T){
 h:=dashboardAuth(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.WriteHeader(204)}),func(_ context.Context,u,p string)bool{return u=="testuser"&&p=="testpassword"})
 var nonce *http.Cookie
 request:=func(method,path,body string,cookie *http.Cookie)*httptest.ResponseRecorder{
  if method=="POST"&&path=="/login"&&nonce!=nil{body+="&csrf="+nonce.Value};r:=httptest.NewRequest(method,"https://builder.local:8080"+path,strings.NewReader(body));r.Header.Set("Origin","https://builder.local:8080");r.Header.Set("Content-Type","application/x-www-form-urlencoded");if cookie!=nil{r.AddCookie(cookie)};if nonce!=nil{r.AddCookie(nonce)};if path=="/login"&&method=="POST"{r.Header.Set("Origin","null");r.Header.Set("Sec-Fetch-Site","same-origin")};w:=httptest.NewRecorder();h.ServeHTTP(w,r);for _,c:=range w.Result().Cookies(){if c.Name=="__Host-maincreate_login"{nonce=c}};return w
 }
 if w:=request("GET","/api/frame","",nil);w.Code!=401{t.Fatal(w.Code)}
 if w:=request("GET","/","",nil);w.Code!=303{t.Fatal(w.Code)}
 if w:=request("GET","/login","",nil);w.Code!=200{t.Fatal(w.Code)}
 if w:=request("POST","/login","username=testuser&password=wrong",nil);w.Code!=401{t.Fatal(w.Code)}
 w:=request("POST","/login","username=testuser&password=testpassword",nil);if w.Code!=303{t.Fatal(w.Code)}
 c:=w.Result().Cookies()[0];if !c.Secure||!c.HttpOnly||c.SameSite!=http.SameSiteStrictMode{t.Fatal("unsafe cookie")}
 if w=request("GET","/api/frame","",c);w.Code!=204{t.Fatal(w.Code)}
 if w=request("POST","/logout","",c);w.Code!=303{t.Fatal(w.Code)}
 if w=request("GET","/api/frame","",c);w.Code!=401{t.Fatal(w.Code)}
}
