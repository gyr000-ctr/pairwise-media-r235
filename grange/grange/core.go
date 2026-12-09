package grange

// MaxCount 是单条记录允许的最大元素数。
const MaxCount = 256

// ErrCode 是错误编号。
type ErrCode int

// 错误编号表。
const (
	ErrTooLong  ErrCode = 1 // 记录长度超过上限（声明元素数 > MaxCount）
	ErrChecksum ErrCode = 2 // v3 记录校验不符
	ErrVersion  ErrCode = 3 // 版本号不支持
	ErrTrunc    ErrCode = 4 // 记录截断（Close 时仍停在记录半途）
)

// 解析阶段。状态转移只依赖“下一个字节”和已保存的定长标量，与 Feed 的
// 切分方式无关：同一条字节流无论整块喂入、按字节喂入还是在任意位置
// 切块，解出的记录序列、极差序列与错误编号序列都完全一致。
const (
	phVersion  byte = iota // 等待版本号字节
	phCount                // 组装大端计数字段（宽度由版本决定：v1=1, v2=2, v3=4）
	phBody                 // 逐字节组装 4 字节小端元素，并更新当前记录极差
	phChecksum             // 仅 v3：等待 1 字节载荷校验和
	phSkip                 // 超长记录：按声明长度丢弃其载荷（含 v3 校验字节）
)

// Parser 逐字节增量解析记录流。
//
// 线格式（与测试构造器一致）：
//
//	ver        1 字节，取值 1/2/3
//	count      大端无符号整数，宽度 w = 版本对应 1/2/4 字节，表示元素个数
//	body       count 个元素，每个元素固定为 4 字节小端 uint32
//	checksum   仅 ver==3：body 全部字节之和（uint8 自然回绕），1 字节
//
// 每条合法记录在完整解析后产出一个 float64，即该记录全部元素的
// 最大值减最小值（按 uint32 无符号比较，结果对 float64 精确可表示）；
// 空载荷记录的极差记为 0。畸形记录只登记错误编号并拒绝产出，随后按
// 协议重新对齐，后续记录继续解析，任何输入都不会导致 panic 或进程退出。
//
// Parser 只保存定长标量状态，不缓存完整记录、不缓存 Feed 分片，因此
// 解析器自身的工作内存与输入长度无关（结构体仅约百字节，远低于 4 KB
// 上限）。每次 Feed 返回的结果切片由该次调用单独分配，调用方可自由持有。
type Parser struct {
	buf  []byte // 保留桩结构字段；本实现为定长状态机，无需可变暂存缓冲
	errs []ErrCode

	phase byte // 当前解析阶段

	ver  byte   // 当前记录的版本号
	hdrN int    // 计数字段尚未读入的字节数
	cnt  uint64 // 计数字段解出的元素个数

	bodyN uint64 // phBody 下尚未消费的载荷字节数
	skipN uint64 // phSkip 下还需跳过的字节数（超长记录的载荷，v3 含校验字节）

	word  uint32 // 当前正在拼装的小端元素
	wordN int    // word 已填充的字节数（0..4）

	lo   uint32 // 当前记录已见元素的最小值
	hi   uint32 // 当前记录已见元素的最大值
	seen bool   // 当前记录是否已见到至少一个元素

	sum    byte // v3 载荷字节累加和（uint8 溢出即模 256）
	closed bool // Close 是否已处理过截断登记（保证重复调用幂等）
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

// addErr 按出现顺序登记一个错误编号。
func (p *Parser) addErr(code ErrCode) {
	p.errs = append(p.errs, code)
}

// emitRange 产出当前记录的极差（max-min）。
func (p *Parser) emitRange(out *[]float64) {
	*out = append(*out, float64(p.hi-p.lo))
}

// startRecord 在计数字段组装完成且计数合法后，初始化一条记录的统计状态。
func (p *Parser) startRecord(out *[]float64) {
	p.word = 0
	p.wordN = 0
	p.lo = 0
	p.hi = 0
	p.seen = false
	p.sum = 0
	p.bodyN = p.cnt * 4

	if p.bodyN == 0 {
		// 空载荷：v3 仍需消费 1 字节校验和；v1/v2 立即产出极差 0。
		if p.ver == 3 {
			p.phase = phChecksum
		} else {
			p.emitRange(out)
			p.phase = phVersion
		}
		return
	}
	p.phase = phBody
}

// Feed 喂入一段字节，返回本次调用内完整解出的每条记录的极差。
//
// Feed 是全量安全的：对任意字节序列都不会 panic，也不返回非空 error；
// 所有畸形情况都通过 Errors() 上报编号并恢复到可继续解析的对齐点。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	var out []float64

	for i := 0; i < len(chunk); i++ {
		b := chunk[i]

		switch p.phase {
		case phVersion:
			w, ok := width(b)
			if !ok {
				// 未知版本没有可用的计数字段宽度，无法定位其载荷边界；
				// 该版本字节自身即一条坏记录（错误 3），只消费这一个
				// 字节，下一字节立即按新版本号重新同步。
				p.addErr(ErrVersion)
				continue
			}
			p.ver = b
			p.cnt = 0
			p.hdrN = w
			p.phase = phCount

		case phCount:
			// 计数字段按大端拼装；宽度至多 4 字节，不会溢出 uint64。
			p.cnt = p.cnt<<8 | uint64(b)
			p.hdrN--
			if p.hdrN > 0 {
				continue
			}

			if p.cnt > MaxCount {
				// 声明元素数超过上限：拒绝该记录并登记错误 1。按声明
				// 长度精确跳过其全部载荷（v3 另含 1 字节校验），使后续
				// 记录从正确边界继续；跳过只用计数器，不按计数分配内存。
				p.addErr(ErrTooLong)
				p.skipN = p.cnt * 4
				if p.ver == 3 {
					p.skipN++
				}
				p.phase = phSkip
				continue
			}
			p.startRecord(&out)

		case phBody:
			// 校验和按载荷原始字节累加，与记录构造方的 byte 求和一致。
			p.sum += b

			// 元素为小端 4 字节，逐字节拼装；元素或其任意字节跨 Feed
			// 切分都由 word/wordN 标量状态自然衔接。
			p.word |= uint32(b) << (uint(p.wordN) * 8)
			p.wordN++
			if p.wordN == 4 {
				v := p.word
				if !p.seen {
					p.lo = v
					p.hi = v
					p.seen = true
				} else {
					if v < p.lo {
						p.lo = v
					}
					if v > p.hi {
						p.hi = v
					}
				}
				p.word = 0
				p.wordN = 0
			}

			p.bodyN--
			if p.bodyN == 0 {
				if p.ver == 3 {
					p.phase = phChecksum
				} else {
					p.emitRange(&out)
					p.phase = phVersion
				}
			}

		case phChecksum:
			// 记录边界已完整。校验不符（错误 2）时拒绝该记录、不产出
			// 统计值；校验通过才产出极差。无论结果如何都回到版本阶段，
			// 后续记录继续解析。
			if b != p.sum {
				p.addErr(ErrChecksum)
			} else {
				p.emitRange(&out)
			}
			p.phase = phVersion

		case phSkip:
			// 丢弃超长记录声明的载荷字节；走完后回到版本阶段。
			p.skipN--
			if p.skipN == 0 {
				p.phase = phVersion
			}
		}
	}

	return out, nil
}

// Close 结束解析。若输入结束时仍有一条合法记录停在计数字段、载荷或
// 校验字节的半途，登记一个截断错误（错误 4）。超长记录已在头部判错，
// 其跳过区未走完不再重复登记。重复调用安全，错误编号只登记一次。
func (p *Parser) Close() error {
	if p.closed {
		return nil
	}
	p.closed = true

	switch p.phase {
	case phCount, phBody, phChecksum:
		p.addErr(ErrTrunc)
	}
	return nil
}

// Errors 返回错误编号序列（按坏记录在流中出现的顺序）。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
