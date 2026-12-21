//! 轻量内核签名支持 —— 用纯 Go 的 goja 引擎加载 third_party/douyin-sign/sign.js 脚本
//!
//! sign.js 为 AGPL-3.0 第三方资产，通过 JS 沙箱加载执行，不修改、不并入 MIT 代码。

package backend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

const DefaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0"

type signEngine struct {
	mu  sync.Mutex
	vm  *goja.Runtime
	fn  goja.Callable
	err error
}

var (
	signOnce    sync.Once
	signEngine_ *signEngine
)

func findSignDir() (string, error) {
	var candidates []string
	if dir := strings.TrimSpace(os.Getenv("DYHUB_SIGN_DIR")); dir != "" {
		candidates = append(candidates, dir)
	}
	if cwd, err := os.Getwd(); err == nil {
		for dir := cwd; ; dir = filepath.Dir(dir) {
			candidates = append(candidates, filepath.Join(dir, "third_party", "douyin-sign"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		for dir := exeDir; ; dir = filepath.Dir(dir) {
			candidates = append(candidates, filepath.Join(dir, "third_party", "douyin-sign"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
		}
	}
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "sign.js")); err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("未找到 third_party/douyin-sign/sign.js 签名脚本（可用 DYHUB_SIGN_DIR 指定目录）")
}

func newSignEngine() *signEngine {
	dir, err := findSignDir()
	if err != nil {
		return &signEngine{err: err}
	}
	source, err := os.ReadFile(filepath.Join(dir, "sign.js"))
	if err != nil {
		return &signEngine{err: fmt.Errorf("读取 sign.js 失败: %w", err)}
	}
	const consoleShim = `
var console = {
  log: function () {}, warn: function () {}, error: function () {},
  info: function () {}, debug: function () {}, trace: function () {}
};
var document = {};
var window = {};
var self = {};
var location = { href: 'https://live.douyin.com/', protocol: 'https:', host: 'live.douyin.com' };
var setTimeout = function () { return 0; };
var clearTimeout = function () {};
var setInterval = function () { return 0; };
var clearInterval = function () {};
`
	prefix := consoleShim + "\nvar navigator = { userAgent: '" + DefaultUA + "' };\n"
	vm := goja.New()
	if _, err := vm.RunString(prefix); err != nil {
		return &signEngine{err: fmt.Errorf("prefix eval: %w", err)}
	}
	if _, err := vm.RunString(string(source)); err != nil {
		return &signEngine{err: fmt.Errorf("script eval: %w", err)}
	}
	v := vm.Get("get_sign")
	fn, ok := goja.AssertFunction(v)
	if !ok {
		return &signEngine{err: fmt.Errorf("读取 get_sign 失败: 不是函数")}
	}
	return &signEngine{vm: vm, fn: fn}
}

func getSignEngine() *signEngine {
	signOnce.Do(func() {
		signEngine_ = newSignEngine()
	})
	return signEngine_
}

// GetSign 调用 sign.js 的 get_sign(md5) 生成 X-Bogus 签名。
func GetSign(md5 string) (string, error) {
	eng := getSignEngine()
	if eng.err != nil {
		return "", eng.err
	}
	eng.mu.Lock()
	defer eng.mu.Unlock()
	res, err := eng.fn(goja.Undefined(), eng.vm.ToValue(md5))
	if err != nil {
		return "", fmt.Errorf("调用 get_sign 失败: %w", err)
	}
	return res.String(), nil
}

// ACSignature 计算 __ac_signature（移植自 DouyinLiveWebFetcher/ac_signature.py）。
func ACSignature(site, nonce, ua string, ts uint64) string {
	units := func(s string) []uint32 {
		out := make([]uint32, 0, len(s))
		for _, r := range s {
			if r <= 0xFFFF {
				out = append(out, uint32(r))
			} else {
				r -= 0x10000
				out = append(out, uint32(0xD800+(r>>10)), uint32(0xDC00+(r&0x3FF)))
			}
		}
		return out
	}
	cal1 := func(s string, iv uint32) uint32 {
		k := iv
		for _, c := range units(s) {
			k = (k ^ c) * 65599
		}
		return k
	}
	cal2 := func(s string, iv uint32) uint32 {
		u := units(s)
		a := uint32(len(u))
		k := iv
		if a == 0 {
			return k
		}
		for i := 0; i < 32; i++ {
			idx := k % a
			k = k*65599 + u[idx]
		}
		return k
	}
	cal3 := func(s string, iv uint32) uint32 {
		k := iv
		for _, c := range units(s) {
			k = k*65599 + c
		}
		return k
	}
	chr := func(c uint32) byte {
		var v uint32
		switch {
		case c < 26:
			v = c + 65
		case c < 52:
			v = c + 71
		case c < 62:
			v = c - 4
		default:
			v = c - 17
		}
		return byte(v)
	}
	enc := func(n uint32) string {
		var b strings.Builder
		for i := 24; i >= 0; i -= 6 {
			b.WriteByte(chr((n >> uint(i)) & 63))
		}
		return b.String()
	}
	s1 := cal1(site, 0)
	s3 := cal1(site, 0)
	s5 := cal2(site, 0)
	s2 := cal2(ua, s1)
	s4 := cal3(ua, s3)
	s6 := cal3(ua, s5)
	s7 := s1 + s2
	s8 := s3 + s4
	s9 := s5 + s6
	s10 := s7 + s8
	s11 := s8 + s9
	s12 := s10 + s11
	s13 := s1 + s4 + s5 + s7 + s9 + s11
	s14 := s2 + s3 + s6 + s8 + s10 + s12
	s15 := s13 + s14
	t := uint32(ts & 0xFFFFFFFF)
	_ = nonce
	return enc(t) + enc(s12) + enc(s15) + enc(t)
}
