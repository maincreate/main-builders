package main

import ("testing";"time")

func TestToolkitHealthCheckDue(t *testing.T){
 now:=time.Now()
 for _,tc:=range []struct{last time.Time;want bool}{
  {time.Time{},true},{now.Add(time.Second),true},
  {now.Add(-8*time.Hour),true},{now.Add(-8*time.Hour+time.Second),false},
  {now,false},
 }{if got:=toolkitHealthCheckDue(tc.last,now);got!=tc.want{t.Errorf("last=%v got=%v want=%v",tc.last,got,tc.want)}}
}
