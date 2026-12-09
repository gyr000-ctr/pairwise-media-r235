#include "core.hpp"

#include <cstddef>
#include <cstdint>
#include <vector>

namespace core {

namespace {

// 单条记录允许的最大元素数（与同族 Go 实现的 MaxCount 一致）。
constexpr std::uint32_t kMaxCount = 256;

// 上次 parse 产生的错误编号；每次 parse 开头清空，容量跨调用复用。
std::vector<int> g_errors;

}  // namespace

std::vector<double> parse(const std::uint8_t* data, std::size_t n) {
  g_errors.clear();
  std::vector<double> results;

  std::size_t pos = 0;
  while (pos < n) {
    const std::uint8_t ver = data[pos];

    int width;
    switch (ver) {
      case 1:
        width = 1;
        break;
      case 2:
        width = 2;
        break;
      case 3:
        width = 4;
        break;
      default:
        // 错误 3：版本号不支持。只消耗这一个字节，下一字节按新记录头重同步。
        g_errors.push_back(3);
        ++pos;
        continue;
    }

    // 记录头 = 版本号 + 大端 count，共 1 + width 字节；头部不完整即截断。
    if (pos + 1u + static_cast<std::size_t>(width) > n) {
      g_errors.push_back(4);  // 错误 4：记录截断
      break;
    }
    std::uint32_t count = 0;
    for (int k = 0; k < width; ++k) {
      count = (count << 8) | data[pos + 1 + static_cast<std::size_t>(k)];
    }

    const std::size_t body_len = static_cast<std::size_t>(count) * 4u;
    const std::size_t checksum_len = (ver == 3 ? 1u : 0u);
    const std::size_t record_len =
        1u + static_cast<std::size_t>(width) + body_len + checksum_len;

    if (count > kMaxCount) {
      // 错误 1：记录长度超过上限。仅登记编号并按声明跨度重同步，
      // 不分配任何内存；若声明的记录在缓冲区尾部不完整，静默丢弃，
      // 不再追加截断错误（长度错误优先）。
      g_errors.push_back(1);
      if (pos + record_len <= n) {
        pos += record_len;
      } else {
        break;
      }
      continue;
    }

    if (pos + record_len > n) {
      g_errors.push_back(4);  // 错误 4：记录截断（载荷或校验和不完整）
      break;
    }

    // 完整记录：用 64 位整数精确累加，杜绝浮点顺序相关的精度漂移。
    const std::size_t body_start = pos + 1u + static_cast<std::size_t>(width);
    std::uint64_t sum = 0;
    for (std::uint32_t i = 0; i < count; ++i) {
      const std::size_t p = body_start + static_cast<std::size_t>(i) * 4u;
      const std::uint32_t v =
          static_cast<std::uint32_t>(data[p]) |
          (static_cast<std::uint32_t>(data[p + 1]) << 8) |
          (static_cast<std::uint32_t>(data[p + 2]) << 16) |
          (static_cast<std::uint32_t>(data[p + 3]) << 24);
      sum += v;
    }

    if (ver == 3) {
      // 校验和仅覆盖载荷字节，uint8 回绕求和。
      std::uint8_t checksum = 0;
      for (std::size_t p = body_start; p < body_start + body_len; ++p) {
        checksum = static_cast<std::uint8_t>(checksum + data[p]);
      }
      if (checksum != data[body_start + body_len]) {
        g_errors.push_back(2);  // 错误 2：校验不符，该记录不出结果
        pos += record_len;
        continue;
      }
    }

    // 整数总和只在此处做一次浮点除法，任意切分得到的位模式完全一致。
    results.push_back(count == 0u
                          ? 0.0
                          : static_cast<double>(sum) /
                                static_cast<double>(count));
    pos += record_len;
  }

  return results;
}

const std::vector<int>& errors() {
  return g_errors;
}

}  // namespace core
