package main
import (
 "bytes"
 "encoding/binary"
 "testing"
)
func TestPreviewPacket(t *testing.T){
 var b bytes.Buffer
 _=binary.Write(&b,binary.BigEndian,uint32(3));b.Write([]byte("abc"))
 _=binary.Write(&b,binary.BigEndian,uint32(0))
 got,e:=readPreviewPacket(&b);if e!=nil||string(got)!="abc"{t.Fatalf("packet %q %v",got,e)}
 got,e=readPreviewPacket(&b);if e!=nil||len(got)!=0{t.Fatalf("empty packet %v",e)}
 _=binary.Write(&b,binary.BigEndian,uint32(4*1024*1024+1))
 if _,e=readPreviewPacket(&b);e==nil{t.Fatal("accepted oversized packet")}
}
