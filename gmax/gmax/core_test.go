package gmax

import (
	"math/rand"
	"runtime"
	"testing"
	"time"
)

func hdr(ver byte, cnt int) []byte {
	w, _ := width(ver)
	b := []byte{ver}
	for i := w - 1; i >= 0; i-- {
		b = append(b, byte(cnt>>(8*i)))
	}
	return b
}

func rec(ver int, vals []uint32) []byte {
	cnt := len(vals)
	out := hdr(byte(ver), cnt)
	body := []byte{}
	for _, v := range vals {
		body = append(body, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	out = append(out, body...)
	if ver == 3 {
		s := byte(0)
		for _, b := range body {
			s += b
		}
		out = append(out, s)
	}
	return out
}

func corpus(seed int64, n int) []byte {
	rnd := rand.New(rand.NewSource(seed))
	out := []byte{}
	for i := 0; i < n; i++ {
		k := rnd.Intn(6) + 1
		vals := make([]uint32, k)
		for j := range vals {
			vals[j] = uint32(rnd.Intn(1000))
		}
		out = append(out, rec(rnd.Intn(3)+1, vals)...)
	}
	return out
}

func runAll(data []byte, chunk int) ([]float64, []ErrCode) {
	p := New()
	out := []float64{}
	for i := 0; i < len(data); i += chunk {
		j := i + chunk
		if j > len(data) {
			j = len(data)
		}
		v, _ := p.Feed(data[i:j])
		out = append(out, v...)
	}
	p.Close()
	return out, p.Errors()
}

func splitAt(data []byte, cuts []int) ([]float64, []ErrCode) {
	p := New()
	out := []float64{}
	prev := 0
	for _, c := range cuts {
		v, _ := p.Feed(data[prev:c])
		out = append(out, v...)
		prev = c
	}
	v, _ := p.Feed(data[prev:])
	out = append(out, v...)
	p.Close()
	return out, p.Errors()
}

func eq(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func eqE(a, b []ErrCode) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var sample = corpus(7, 40)
var mix = append(append(rec(1, []uint32{1, 2}), rec(3, []uint32{3})...), rec(2, []uint32{4, 5})...)
var big = corpus(11, 4*1024*1024/16)

func TestWhole(t *testing.T) {
	got, _ := runAll(sample, len(sample))
	want, _ := runAll(sample, len(sample))
	if len(got) == 0 {
		t.Fatal("no results")
	}
	if !eq(got, want) {
		t.Fatal("whole mismatch")
	}
}

func TestExpectedTable(t *testing.T) {
	got, errs := runAll(mix, len(mix))
	if len(got) != 3 {
		t.Fatalf("expected 3 records, got %d", len(got))
	}
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
}

func TestByteSplit(t *testing.T) {
	a, ea := runAll(sample, len(sample))
	cuts := []int{}
	for i := 1; i < len(sample); i++ {
		cuts = append(cuts, i)
	}
	b, eb := splitAt(sample, cuts)
	if len(a) == 0 || len(b) == 0 {
		t.Fatal("no results")
	}
	if !eq(a, b) || !eqE(ea, eb) {
		t.Fatal("byte split mismatch")
	}
}

func TestHalves(t *testing.T) {
	a, _ := runAll(sample, len(sample))
	b, _ := runAll(sample, len(sample)/2+1)
	if len(a) == 0 || len(b) == 0 {
		t.Fatal("no results")
	}
	if !eq(a, b) {
		t.Fatal("halves mismatch")
	}
}

func TestFieldBoundaries(t *testing.T) {
	a, _ := runAll(mix, len(mix))
	if len(a) == 0 {
		t.Fatal("no results")
	}
	for k := 1; k < len(mix); k++ {
		b, _ := splitAt(mix, []int{k})
		if !eq(a, b) {
			t.Fatalf("boundary %d mismatch", k)
		}
	}
}

func TestRandom300(t *testing.T) {
	a, _ := runAll(sample, len(sample))
	if len(a) == 0 {
		t.Fatal("no results")
	}
	for s := 0; s < 300; s++ {
		rnd := rand.New(rand.NewSource(int64(s)))
		n := 12
		cuts := make([]int, n)
		for i := range cuts {
			cuts[i] = rnd.Intn(len(sample)-1) + 1
		}
		for i := 1; i < len(cuts); i++ {
			for j := i; j > 0 && cuts[j] < cuts[j-1]; j-- {
				cuts[j], cuts[j-1] = cuts[j-1], cuts[j]
			}
		}
		b, _ := splitAt(sample, cuts)
		if !eq(a, b) {
			t.Fatalf("random %d mismatch", s)
		}
	}
}

func TestVersionMix(t *testing.T) {
	if len(mix) == 0 {
		t.Fatal("empty mix")
	}
	got, errs := runAll(mix, len(mix))
	if len(got) != 3 || len(errs) != 0 {
		t.Fatalf("version mix mismatch: %v %v", got, errs)
	}
}

func TestBadVersion(t *testing.T) {
	data := append(append(rec(1, []uint32{1}), byte(9)), rec(1, []uint32{2})...)
	got, errs := runAll(data, len(data))
	if len(got) != 2 || !eqE(errs, []ErrCode{ErrVersion}) {
		t.Fatalf("bad version mismatch: %v %v", got, errs)
	}
}

func TestBadChecksum(t *testing.T) {
	r := rec(3, []uint32{7, 8})
	r[len(r)-1] ^= 0xFF
	_, errs := runAll(r, len(r))
	if !eqE(errs, []ErrCode{ErrChecksum}) {
		t.Fatalf("bad checksum mismatch: %v", errs)
	}
}

func TestTruncated(t *testing.T) {
	data := append(rec(1, []uint32{1}), hdr(2, 9)...)
	_, errs := runAll(data, len(data))
	if !eqE(errs, []ErrCode{ErrTrunc}) {
		t.Fatalf("truncated mismatch: %v", errs)
	}
}

func TestTooLong(t *testing.T) {
	_, errs := runAll(hdr(2, 2000), 2)
	if !eqE(errs, []ErrCode{ErrTooLong}) {
		t.Fatalf("too long mismatch: %v", errs)
	}
}

func TestEmptyPayload(t *testing.T) {
	got, errs := runAll(append(rec(1, nil), rec(2, nil)...), 3)
	if len(errs) != 0 || len(got) != 2 {
		t.Fatalf("empty payload mismatch: %v %v", got, errs)
	}
}

func TestNoGrowth(t *testing.T) {
	chunk := corpus(3, 64)
	p := New()
	got := 0
	for i := 0; i < 20; i++ {
		v, _ := p.Feed(chunk)
		got += len(v)
	}
	if got == 0 {
		t.Fatal("no results produced")
	}
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < 200; i++ {
		p.Feed(chunk)
	}
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if after.HeapInuse > before.HeapInuse+64*1024 {
		t.Fatalf("memory grows: %d -> %d", before.HeapInuse, after.HeapInuse)
	}
}

func TestThroughput(t *testing.T) {
	p := New()
	got := 0
	start := time.Now()
	for i := 0; i < len(big); i += 4096 {
		j := i + 4096
		if j > len(big) {
			j = len(big)
		}
		v, _ := p.Feed(big[i:j])
		got += len(v)
	}
	p.Close()
	if got == 0 {
		t.Fatal("no results produced")
	}
	dt := time.Since(start).Seconds()
	rate := float64(len(big)) / dt
	if rate < 1024*1024 {
		t.Fatalf("throughput too low: %.0f B/s", rate)
	}
}

func TestDeterministic(t *testing.T) {
	a, ea := runAll(sample, len(sample))
	b, eb := runAll(sample, len(sample))
	if len(a) == 0 {
		t.Fatal("no results")
	}
	if !eq(a, b) || !eqE(ea, eb) {
		t.Fatal("non deterministic")
	}
}

func TestCrossChunkSkip(t *testing.T) {
	bad := rec(3, nil)
	bad = append(hdr(3, 2000), make([]byte, 2000*4+1)...)
	data := append(bad, rec(1, []uint32{5, 6})...)
	vv, ee := runAll(data, 7)
	if len(vv) != 1 || vv[0] != 6 || !eqE(ee, []ErrCode{ErrTooLong}) {
		t.Fatalf("cross chunk skip: %v %v", vv, ee)
	}
	vv, ee = runAll(data, len(data))
	if len(vv) != 1 || vv[0] != 6 || !eqE(ee, []ErrCode{ErrTooLong}) {
		t.Fatalf("whole skip: %v %v", vv, ee)
	}
}

func TestTruncEveryPrefix(t *testing.T) {
	recs := append(corpus(5, 6), rec(3, []uint32{9, 1})...)
	// 记录边界：前缀恰好落在边界上时不应报截断。
	bounds := map[int]bool{}
	off := 0
	for _, r := range records(5, 6) {
		off += len(r)
		bounds[off] = true
	}
	off += len(rec(3, []uint32{9, 1}))
	bounds[off] = true
	whole, _ := runAll(recs, len(recs))
	for k := 1; k < len(recs); k++ {
		vv, ee := runAll(recs[:k], k)
		if len(vv) > len(whole) || !eq(vv, whole[:len(vv)]) {
			t.Fatalf("prefix %d mismatch", k)
		}
		if bounds[k] {
			continue
		}
		if len(ee) == 0 || ee[len(ee)-1] != ErrTrunc {
			t.Fatalf("prefix %d missing trunc: %v", k, ee)
		}
	}
}

func TestEmptyChunks(t *testing.T) {
	a0, e0 := runAll(mix, len(mix))
	b0, eb0 := splitAt(mix, []int{0, 0, 0, len(mix), len(mix)})
	if !eq(a0, b0) || !eqE(e0, eb0) {
		t.Fatalf("empty cut mismatch")
	}
	a, ea := runAll(mix, len(mix))
	b, eb := runAll(mix, 1)
	if !eq(a, b) || !eqE(ea, eb) {
		t.Fatalf("chunk size independence")
	}
	p := New()
	for i := 0; i < 3; i++ {
		v, _ := p.Feed(nil)
		if len(v) != 0 {
			t.Fatalf("nil chunk produced results")
		}
	}
}

func TestCloseIdempotent(t *testing.T) {
	p := New()
	p.Feed(hdr(2, 9))
	if err := p.Close(); err == nil {
		t.Fatal("expected close error")
	}
	p.Close()
	if !eqE(p.Errors(), []ErrCode{ErrTrunc}) {
		t.Fatalf("double close: %v", p.Errors())
	}
}

func TestMaxCountExactly(t *testing.T) {
	vals := make([]uint32, MaxCount)
	for i := range vals {
		vals[i] = uint32(i)
	}
	vv, ee := runAll(rec(3, vals), 3)
	if len(vv) != 1 || vv[0] != float64(MaxCount-1) || len(ee) != 0 {
		t.Fatalf("max count: %v %v", vv, ee)
	}
	vn, ee := runAll(rec(2, append(vals, 7)), 3)
	if len(ee) != 1 || ee[0] != ErrTooLong || len(vn) != 0 {
		t.Fatalf("over max count: %v %v", vn, ee)
	}
}

func TestInterleavedParsers(t *testing.T) {
	a, b := New(), New()
	va, _ := a.Feed(rec(1, []uint32{5}))
	half := rec(3, []uint32{1, 9})
	vb, _ := b.Feed(half[:3])
	va2, _ := a.Feed(rec(2, []uint32{3, 4}))
	vb2, _ := b.Feed(half[3:])
	b.Close()
	sum := append(va, va2...)
	if len(sum) != 2 || sum[0] != 5 || sum[1] != 4 {
		t.Fatalf("parser a: %v", sum)
	}
	if len(vb)+len(vb2) != 1 || vb2[0] != 9 {
		t.Fatalf("parser b: %v %v", vb, vb2)
	}
}

// records 生成与 corpus 相同种子的逐条记录切片。
func records(seed int64, n int) [][]byte {
	rnd := rand.New(rand.NewSource(seed))
	out := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		k := rnd.Intn(6) + 1
		vals := make([]uint32, k)
		for j := range vals {
			vals[j] = uint32(rnd.Intn(1000))
		}
		out = append(out, rec(rnd.Intn(3)+1, vals))
	}
	return out
}
