//go:build tools

package mobilecore

// gomobile bind 需要模块里能找到 golang.org/x/mobile/bind（这里只为把它留在 go.mod 里，不参与编译）。
import _ "golang.org/x/mobile/bind"
