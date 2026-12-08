//go:build !linux

package main
import "errors"
func executeSyntheticTouch(config,string,string,string,string,string,string,string,string)(string,error){return "",errors.New("synthetic input requires Linux")}
