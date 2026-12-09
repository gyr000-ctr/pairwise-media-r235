package gmax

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

// ParseError 是解析结束时返回的具体错误。
type ParseError struct {
	Code ErrCode
}

// Error 实现 error 接口。
func (e *ParseError) Error() string {
	switch e.Code {
	case ErrTooLong:
		return "gmax: 记录长度超过上限"
	case ErrChecksum:
		return "gmax: 校验不符"
	case ErrVersion:
		return "gmax: 版本号不支持"
	case ErrTrunc:
		return "gmax: 记录截断"
	}
	return "gmax: 未知错误"
}

// stage 是解析器所处的状态。
type stage uint8

const (
	stageVersion stage = iota // 等待版本字节
	stageCount                // 读取元素个数
	stageBody                 // 读取元素负载
	stageCheck                // 读取校验字节
	stageSkip                 // 跳过超长记录的负载
)

// Parser 逐字节增量解析记录流。
//
// 解析器不缓存整条记录：所有中间状态都由固定大小的标量组成，
// 因此无论输入如何切分、记录多长，内存占用都保持不变。
type Parser struct {
	st     stage
	ver    byte
	w      int
	have   int
	cnt    int
	rem    int
	cur    uint32
	ele    int
	max    uint32
	sum    byte
	cntVal uint32
	skip   uint64
	closed bool
	errs   []ErrCode
}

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

// New 构造解析器。
func New() *Parser {
	return &Parser{}
}

// Feed 喂入一段字节，返回本次解出的结果。
//
// 错误通过 Errors 上报；Feed 的返回值不会因为坏记录而中断，
// 坏记录之后仍会继续解析后续记录。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	if p.closed {
		return nil, nil
	}
	var out []float64
	for _, b := range chunk {
		switch p.st {
		case stageVersion:
			w, ok := width(b)
			if !ok {
				p.errs = append(p.errs, ErrVersion)
				continue
			}
			p.ver, p.w = b, w
			p.have, p.cntVal = 0, 0
			p.st = stageCount
		case stageCount:
			p.cntVal = p.cntVal<<8 | uint32(b)
			p.have++
			if p.have < p.w {
				continue
			}
			if p.cntVal > MaxCount {
				p.errs = append(p.errs, ErrTooLong)
				p.skip = uint64(p.cntVal) * 4
				if p.ver == 3 {
					p.skip++ // 版本 3 还有 1 字节校验
				}
				if p.skip == 0 {
					p.st = stageVersion
				} else {
					p.st = stageSkip
				}
				continue
			}
			p.cnt = int(p.cntVal)
			p.rem = p.cnt
			p.cur, p.ele, p.max, p.sum = 0, 0, 0, 0
			switch {
			case p.rem > 0:
				p.st = stageBody
			case p.ver == 3:
				p.st = stageCheck
			default:
				out = append(out, 0)
				p.st = stageVersion
			}
		case stageBody:
			p.cur |= uint32(b) << (8 * p.ele)
			p.sum += b
			p.ele++
			if p.ele < 4 {
				continue
			}
			if p.cur > p.max {
				p.max = p.cur
			}
			p.cur, p.ele = 0, 0
			p.rem--
			if p.rem > 0 {
				continue
			}
			if p.ver == 3 {
				p.st = stageCheck
				continue
			}
			out = append(out, float64(p.max))
			p.st = stageVersion
		case stageCheck:
			if b != p.sum {
				p.errs = append(p.errs, ErrChecksum)
			} else {
				out = append(out, float64(p.max))
			}
			p.st = stageVersion
		case stageSkip:
			p.skip--
			if p.skip == 0 {
				p.st = stageVersion
			}
		}
	}
	return out, nil
}

// Close 结束解析并给出截断错误。
//
// 若流在记录中途结束（包括头部、负载或校验未读全），上报 ErrTrunc；
// 正在跳过的超长记录负载不计入截断，其错误已在读头时上报。
func (p *Parser) Close() error {
	if p.closed {
		return nil
	}
	p.closed = true
	switch p.st {
	case stageVersion, stageSkip:
		return nil
	}
	p.errs = append(p.errs, ErrTrunc)
	return &ParseError{Code: ErrTrunc}
}

// Errors 返回错误编号序列。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
