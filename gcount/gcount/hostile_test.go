//go:build !race

package gcount

import (
	"math/rand"
	"runtime"
	"testing"
)

// TestHostileStream 检查畸形字节流（非法版本、超长、截断、随机数据混排）
// 下内存不随流增长、错误序列有界、且进程不 panic。
func TestHostileStream(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	p := New()
	feed := func(n int) {
		chunk := make([]byte, n)
		switch rnd.Intn(3) {
		case 0:
			for j := range chunk {
				chunk[j] = 9 // 非法版本字节洪泛
			}
		case 1:
			if n >= 3 {
				chunk[0], chunk[1], chunk[2] = 2, 0xFF, 0xFF // 超长
			}
		default:
			for j := range chunk {
				chunk[j] = byte(rnd.Intn(256))
			}
		}
		p.Feed(chunk)
	}
	for i := 0; i < 100; i++ {
		feed(rnd.Intn(64) + 1)
	}
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < 20000; i++ {
		feed(rnd.Intn(64) + 1)
	}
	p.Close()
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if delta := int64(after.HeapInuse) - int64(before.HeapInuse); delta > 1024 {
		t.Fatalf("heap grows on hostile stream: %d bytes", delta)
	}
	if len(p.Errors()) > maxErrors {
		t.Fatalf("errors unbounded: %d", len(p.Errors()))
	}
}
