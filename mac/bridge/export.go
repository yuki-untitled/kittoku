package main

// C から呼ぶ入口。Swift は KittokuCall に JSON を渡し、返った文字列を KittokuFree で解放する。
// go build -buildmode=c-archive で libkittoku.a と libkittoku.h を作る（mac/build.sh）。

/*
#include <stdlib.h>
*/
import "C"

import "unsafe"

//export KittokuCall
func KittokuCall(req *C.char) *C.char {
	return C.CString(string(call([]byte(C.GoString(req)))))
}

//export KittokuFree
func KittokuFree(p *C.char) { C.free(unsafe.Pointer(p)) }

func main() {}
