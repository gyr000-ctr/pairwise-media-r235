package gcount

import "errors"

// MaxCount 是单条记录允许的最大元素数。
const MaxCount = 256

// ErrCode 是错误编号。
type ErrCode int

// 错误编号表。
const (
	ErrTooLong  ErrCode = 1
	ErrChecksum ErrCode = 2
	ErrVersion  ErrCode = 3
	ErrTrunc    ErrCode = 4
)

// errTruncated 由 Close 返回，表示流在记录中途结束。
var errTruncated = errors.New("gcount: truncated record")

func width(ver byte) (int, bool) {
	switch ver {
	case 1:
		return 1, true
	case 2:
		return 2, true
	case 3:
		return 4, true
	}
	return 0, false
}

// maxErrors 限制错误序列的存储上限：畸形字节流可能产生任意多的错误，
// 若无限追加会使内存随流增长。上限为 256 个 ErrCode（约 2 KiB），
// 配合解析器自身字段仍远低于 4 KiB 的峰值内存目标。超出上限的错误不再记录。
const maxErrors = 256

// 解析器状态。记录按字节逐个推进，任何时候最多只保存当前记录的几个标量字段，
// 不缓存输入，因此内存占用与流长度无关。
const (
	stVersion = iota // 等待版本字节
	stCount          // 读取计数字段（大端，宽度由版本决定）
	stBody           // 读取载荷；版本 3 的最后 1 字节是校验和
	stSkip           // 丢弃超长记录剩余的字节
)

// Parser 逐字节增量解析记录流。
type Parser struct {
	errs []ErrCode

	st       int
	ver      byte
	hdrLeft  int    // 计数字段剩余字节数
	cnt      uint64 // 已累计的元素数（用 uint64 避免 32 位平台上 4 字节计数溢出）
	bodyLeft int    // 当前记录剩余字节数（版本 3 含校验和）
	sum      byte
	skipLeft uint64 // 超长记录待丢弃的字节数（计数可达 2^32-1，不能放进 int32）
}

// report 记录一个错误编号，超过上限后静默丢弃。
// errs 在首次使用时一次性分配固定容量，避免追加过程出现扩容尖峰。
func (p *Parser) report(code ErrCode) {
	if p.errs == nil {
		p.errs = make([]ErrCode, 0, maxErrors)
	}
	if len(p.errs) < cap(p.errs) {
		p.errs = append(p.errs, code)
	}
}

// New 构造解析器。
func New() *Parser {
	return &Parser{}
}

// Feed 喂入一段字节，返回本次解出的结果。
// 只有完整且校验通过的记录才会产生结果，因此对同一数据流任意切分喂入，
// 结果序列都是整条解析结果的前缀，与一次喂入完全一致。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	var out []float64
	for _, b := range chunk {
		switch p.st {
		case stVersion:
			w, ok := width(b)
			if !ok {
				// 版本非法：仅消费这一个字节，随后按版本字节重新同步。
				p.report(ErrVersion)
				continue
			}
			p.ver = b
			p.hdrLeft = w
			p.cnt = 0
			p.st = stCount

		case stCount:
			p.cnt = p.cnt<<8 | uint64(b)
			p.hdrLeft--
			if p.hdrLeft > 0 {
				continue
			}
			if p.cnt > MaxCount {
				p.report(ErrTooLong)
				p.skipLeft = 4 * p.cnt // 载荷字节
				if p.ver == 3 {
					p.skipLeft++ // 校验和字节
				}
				p.st = stSkip
				continue
			}
			p.bodyLeft = 4 * int(p.cnt)
			if p.ver == 3 {
				p.bodyLeft++
			}
			p.sum = 0
			if p.bodyLeft == 0 {
				// 空载荷（版本 1/2）在头部结束处即完成。
				out = append(out, float64(p.cnt))
				p.st = stVersion
			} else {
				p.st = stBody
			}

		case stBody:
			if p.ver == 3 {
				if p.bodyLeft == 1 {
					// 校验和字节：与载荷字节之和比较。
					if b != p.sum {
						p.report(ErrChecksum)
					} else {
						out = append(out, float64(p.cnt))
					}
					p.bodyLeft = 0
					p.st = stVersion
					continue
				}
				p.sum += b
			}
			p.bodyLeft--
			if p.bodyLeft == 0 {
				out = append(out, float64(p.cnt))
				p.st = stVersion
			}

		case stSkip:
			p.skipLeft--
			if p.skipLeft == 0 {
				p.st = stVersion
			}
		}
	}
	return out, nil
}

// Close 结束解析并给出截断错误。
func (p *Parser) Close() error {
	switch p.st {
	case stCount, stBody:
		p.report(ErrTrunc)
		p.st = stVersion // 重复调用 Close 不重复报错
		return errTruncated
	}
	// stVersion：流正好停在记录边界；stSkip：超长记录已报 ErrTooLong，
	// 其余字节本就属于要丢弃的内容，流尾不算截断。
	return nil
}

// Errors 返回错误编号序列。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
