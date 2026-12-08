//go:build !linux

package main
import "errors"
func serialCaptureBusy(string)bool{return false}
func startSerialCapture(string,string,string,string)(string,error){return "",errors.New("serial capture requires Linux")}
func readSerialCapture(config,string,string)(string,error){return "",errors.New("serial capture requires Linux")}
func stopSerialCapture(string)(string,error){return "",errors.New("serial capture requires Linux")}

func suspendSerialForTool(string)(func(),error){return func(){},nil}
func listSerialCaptures(config,string)(string,error){return "",errors.New("serial capture requires Linux")}

func restoreSerialEnrollments()error{return nil}

func startSerialCaptureWithLimit(string,string,string,string,string)(string,error){return "",errors.New("serial capture requires Linux")}
