package gcount

import "testing"

// badStream 混合了好记录与各类坏记录，且最后一字节为合法记录边界。
func badStream() []byte {
	b := append(rec(1, []uint32{1}), 9)
	b = append(b, rec(3, []uint32{3})[:5]...) // 截断的版本 3 记录（缺载荷与校验和）
	b = append(b, rec(4, []uint32{4, 5})...)  // 非法版本 + 3 个后续字节
	b = append(b, rec(2, []uint32{9})...)     // 好记录：从上面残片的第 1 字节起
	return b
}

// TestSplitInvarianceWithErrors 任意切法（含逐字节）在含坏记录的数据上
// 结果与错误序列也必须与整条解析一致。
func TestSplitInvarianceWithErrors(t *testing.T) {
	data := badStream()
	whole, ew := runAll(data, len(data))
	for chunk := 1; chunk <= len(data); chunk++ {
		got, ge := runAll(data, chunk)
		if !eq(whole, got) || !eqE(ew, ge) {
			t.Fatalf("chunk %d mismatch: %v/%v vs %v/%v", chunk, whole, ew, got, ge)
		}
	}
}

// TestTruncatedThenContinue 截断只发生在流尾；坏记录之后记录仍继续解析。
func TestTruncatedThenContinue(t *testing.T) {
	data := append(append(rec(1, []uint32{1}), 9), rec(1, []uint32{2})...)
	got, errs := runAll(data, 3)
	if len(got) != 2 || !eqE(errs, []ErrCode{ErrVersion}) {
		t.Fatalf("got %v errs %v", got, errs)
	}
}

// TestTooLongResync 超长记录整条丢弃（含载荷与版本 3 校验和），后续记录正常。
func TestTooLongResync(t *testing.T) {
	long := hdr(2, 300)
	garbage := make([]byte, 4*300)
	for i := range garbage {
		garbage[i] = 0xAA
	}
	data := append(long, garbage...)
	data = append(data, rec(1, []uint32{7})...)
	got, errs := runAll(data, len(data))
	// gcount 输出每条记录的元素条数；rec(1,{7}) 只有 1 个元素。
	if len(got) != 1 || got[0] != 1 || !eqE(errs, []ErrCode{ErrTooLong}) {
		t.Fatalf("got %v errs %v", got, errs)
	}
}

// TestTruncatedHeader 计数字段未读满即结束，Close 报告截断。
func TestTruncatedHeader(t *testing.T) {
	for _, data := range [][]byte{{3, 0}, {3, 0, 0}, {2, 0, 0, 3, 0}} {
		_, errs := runAll(data, len(data))
		if !eqE(errs, []ErrCode{ErrTrunc}) {
			t.Fatalf("%v: errs %v", data, errs)
		}
	}
}

// TestMaxCountBoundary 恰好 MaxCount 的记录合法，MaxCount+1 报超长。
// 版本 1 的 1 字节计数字段最大只能表示 255，故用版本 2 测 256。
func TestMaxCountBoundary(t *testing.T) {
	vals := make([]uint32, MaxCount)
	for i := range vals {
		vals[i] = uint32(i)
	}
	data := rec(2, vals)
	got, errs := runAll(data, len(data))
	if len(got) != 1 || got[0] != MaxCount || len(errs) != 0 {
		t.Fatalf("got %v errs %v", got, errs)
	}
	_, errs = runAll(hdr(2, MaxCount+1), len(hdr(2, MaxCount+1)))
	if !eqE(errs, []ErrCode{ErrTooLong}) {
		t.Fatalf("errs %v", errs)
	}
}
