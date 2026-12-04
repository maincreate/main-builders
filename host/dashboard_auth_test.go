package main
import("context";"net/http";"net/http/httptest";"strings";"testing")
func TestDashboardAuth(t *testing.T){
 h:=dashboardAuth(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.WriteHeader(204)}),func(_ context.Context,u,p string)bool{return u=="testuser"&&p=="testpassword"})
 request:=func(method,path,body string,cookie *http.Cookie)*httptest.ResponseRecorder{
  r:=httptest.NewRequest(method,"https://builder.local:8080"+path,strings.NewReader(body));r.Header.Set("Origin","https://builder.local:8080");r.Header.Set("Content-Type","application/x-www-form-urlencoded");if cookie!=nil{r.AddCookie(cookie)};w:=httptest.NewRecorder();h.ServeHTTP(w,r);return w
 }
 if w:=request("GET","/api/frame","",nil);w.Code!=401{t.Fatal(w.Code)}
 if w:=request("GET","/","",nil);w.Code!=303{t.Fatal(w.Code)}
 if w:=request("POST","/login","username=testuser&password=wrong",nil);w.Code!=401{t.Fatal(w.Code)}
 w:=request("POST","/login","username=testuser&password=testpassword",nil);if w.Code!=303{t.Fatal(w.Code)}
 c:=w.Result().Cookies()[0];if !c.Secure||!c.HttpOnly||c.SameSite!=http.SameSiteStrictMode{t.Fatal("unsafe cookie")}
 if w=request("GET","/api/frame","",c);w.Code!=204{t.Fatal(w.Code)}
 if w=request("POST","/logout","",c);w.Code!=303{t.Fatal(w.Code)}
 if w=request("GET","/api/frame","",c);w.Code!=401{t.Fatal(w.Code)}
}
