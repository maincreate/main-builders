package main
import "testing"
func TestPreviewFallback(t *testing.T){
 for _,c:=range []struct{requested,last,want int}{{30,15,15},{15,0,5},{5,0,5},{10,15,5}}{
 if got:=previewFallback(c.requested,c.last);got!=c.want{t.Fatalf("fallback %v: %d",c,got)}
 }
}
