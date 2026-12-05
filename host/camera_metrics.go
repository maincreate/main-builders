package main

import ("time";"math";"sync";"strings")

// Capture health is measured before browser delivery or recording downsampling.
type captureEvent struct{
 At time.Time `json:"at"`
 Kind string `json:"kind"`
 Detail string `json:"detail"`
 GapMS float64 `json:"gap_ms,omitempty"`
}
type captureStats struct{
 First time.Time `json:"first_frame_at"`
 Last time.Time `json:"last_frame_at"`
 Frames uint64 `json:"received_frames"`
 Bytes uint64 `json:"received_bytes"`
 Attempts int `json:"attempts_with_frames"`
 AttemptStarts int `json:"attempts_started"`
 AttemptEnds int `json:"attempts_ended"`
 NativeDropped uint64 `json:"native_sequence_gaps"`
 NativeSamples uint64 `json:"native_sequence_samples"`
 NativeResets uint64 `json:"native_sequence_resets"`
 GapCount uint64 `json:"host_gap_count"`
 MaxHostGapMS float64 `json:"max_host_gap_ms"`
 MaxDeviceGapMS float64 `json:"max_device_gap_ms"`
 USB string `json:"usb_speed,omitempty"`
 Encoder string `json:"encoder,omitempty"`
 EffectiveFPS int `json:"effective_fps"`
 SensorFPS float64 `json:"sensor_fps,omitempty"`
 AvgEncodeMS float64 `json:"mean_host_encode_ms"`
 MaxPipeWriteMS float64 `json:"max_pipe_write_ms"`
 Events []captureEvent `json:"events,omitempty"`
 lastSeq *int64
 lastDevice *float64
 lastAttempt uint64
}
func(s *captureStats) event(at time.Time,kind,detail string,gap float64){
 if kind=="attempt_started"{s.AttemptStarts++};if kind=="attempt_ended"{s.AttemptEnds++};if len(detail)>2048{detail=detail[len(detail)-2048:]}
 if len(s.Events)>=32{s.Events=append([]captureEvent(nil),s.Events[len(s.Events)-31:]...)}
 s.Events=append(s.Events,captureEvent{at.UTC(),kind,detail,gap})
}
func(s *captureStats) observe(at time.Time,meta previewMeta,bytes,fps int,attempt uint64){
 if s.Frames==0{s.First=at}
 if s.Frames==0||attempt!=s.lastAttempt{s.Attempts++;s.lastSeq=nil;s.lastDevice=nil;s.lastAttempt=attempt}
 if !s.Last.IsZero(){gap:=float64(at.Sub(s.Last))/float64(time.Millisecond);s.MaxHostGapMS=math.Max(s.MaxHostGapMS,gap);limit:=100.0;if fps>0{limit=math.Max(limit,2500.0/float64(fps))};if gap>limit{s.GapCount++;s.event(at,"host_frame_gap","Interval between received JPEGs",gap)}}
 if meta.NativeSequence!=nil{s.NativeSamples++;if s.lastSeq!=nil{delta:=*meta.NativeSequence-*s.lastSeq;if delta>1{s.NativeDropped+=uint64(delta-1)}else if delta<=0{s.NativeResets++}};v:=*meta.NativeSequence;s.lastSeq=&v}
 if meta.DeviceTimeMS!=nil{if s.lastDevice!=nil{delta:=*meta.DeviceTimeMS-*s.lastDevice;if delta>=0{s.MaxDeviceGapMS=math.Max(s.MaxDeviceGapMS,delta)}};v:=*meta.DeviceTimeMS;s.lastDevice=&v}
 s.Frames++;s.Bytes+=uint64(bytes);s.Last=at;s.EffectiveFPS=fps
 if meta.USB!=""{s.USB=meta.USB};if meta.Encoder!=""{s.Encoder=meta.Encoder};if meta.SensorFPS>0{s.SensorFPS=meta.SensorFPS}
 s.AvgEncodeMS+=(meta.EncodeMS-s.AvgEncodeMS)/float64(s.Frames);s.MaxPipeWriteMS=math.Max(s.MaxPipeWriteMS,meta.PipeWriteMS)
}
func(s captureStats) snapshot()map[string]any{
 elapsed:=s.Last.Sub(s.First).Seconds();rate:=0.0;if s.Frames>1&&elapsed>0{rate=float64(s.Frames-1)/elapsed}
 s.Events=append([]captureEvent(nil),s.Events...)
 return map[string]any{"received_fps":rate,"stats":s}
}

// Keep only the most recent SDK diagnostic bytes, never unbounded logs.
type captureLogTail struct{mu sync.Mutex;buf []byte}
func(t *captureLogTail) Write(p []byte)(int,error){
 t.mu.Lock();defer t.mu.Unlock();const limit=2048
 if len(p)>=limit{t.buf=append(t.buf[:0],p[len(p)-limit:]...)}else{if len(t.buf)+len(p)>limit{n:=len(t.buf)+len(p)-limit;copy(t.buf,t.buf[n:]);t.buf=t.buf[:len(t.buf)-n]};t.buf=append(t.buf,p...)}
 return len(p),nil
}
func(t *captureLogTail) text()string{t.mu.Lock();defer t.mu.Unlock();return strings.TrimSpace(string(t.buf))}
