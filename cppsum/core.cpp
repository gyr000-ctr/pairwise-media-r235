#include "core.hpp"

#include <cstdint>

namespace core {

namespace {

// 单条记录允许的最大元素数（与同族任务的 MaxCount 约定一致）。
constexpr std::uint32_t kMaxCount = 256;

// 上次 parse 的产出与错误编号；parse 开头清空，仅保留容量。
std::vector<double> g_results;
std::vector<int> g_errors;

// 返回版本对应的 count 字段宽度；不支持的版本返回 0。
int count_width(std::uint8_t ver) {
  switch (ver) {
    case 1:
      return 1;
    case 2:
      return 2;
    case 3:
      return 4;
    default:
      return 0;
  }
}

}  // namespace

std::vector<double> parse(const std::uint8_t* data, std::size_t n) {
  g_results.clear();
  g_errors.clear();

  std::size_t i = 0;
  while (i < n) {
    const std::uint8_t ver = data[i];
    const int w = count_width(ver);

    // 错误 3：版本号不支持。该字节本身构成一条坏记录，跳过 1 字节后继续。
    if (w == 0) {
      g_errors.push_back(3);
      ++i;
      continue;
    }

    const std::size_t header = 1u + static_cast<std::size_t>(w);

    // 错误 4：连 count 字段都没接收完整，记录截断，无法继续定位。
    if (n - i < header) {
      g_errors.push_back(4);
      break;
    }

    // count 为大端序，宽度由版本决定。
    std::uint32_t count = 0;
    for (int k = 0; k < w; ++k) {
      count = (count << 8) | static_cast<std::uint32_t>(data[i + 1 + k]);
    }

    // 用 64 位计算帧长，避免在 32 位 size_t 平台上 count*4 回绕。
    const std::uint64_t payload = static_cast<std::uint64_t>(count) * 4ull;
    const std::uint64_t check_byte = (ver == 3 ? 1ull : 0ull);
    const std::uint64_t need = static_cast<std::uint64_t>(header) + payload + check_byte;

    // 错误 1：记录长度超过上限。count 非法优先于截断判定；
    // 若声明的整条记录仍在缓冲区内则跳过它继续解析，否则无法再同步，停止。
    if (count > kMaxCount) {
      g_errors.push_back(1);
      if (need > static_cast<std::uint64_t>(n - i)) break;
      i += static_cast<std::size_t>(need);
      continue;
    }

    // 错误 4：合法头但载荷（含校验字节）未接收完整。
    if (need > static_cast<std::uint64_t>(n - i)) {
      g_errors.push_back(4);
      break;
    }

    // 记录在缓冲区内完整成帧：逐值解码，小端 uint32。
    const std::uint8_t* p = data + i + header;
    std::uint64_t sum = 0;
    for (std::uint32_t k = 0; k < count; ++k) {
      const std::uint32_t v =
          static_cast<std::uint32_t>(p[0]) |
          (static_cast<std::uint32_t>(p[1]) << 8) |
          (static_cast<std::uint32_t>(p[2]) << 16) |
          (static_cast<std::uint32_t>(p[3]) << 24);
      sum += v;
      p += 4;
    }

    // 错误 2：v3 校验不符（载荷字节按 uint8 回绕求和）。
    // 坏记录不产出统计值，但其长度已知，跳过整条后继续解析后续记录。
    if (ver == 3) {
      std::uint8_t checksum = 0;
      const std::uint8_t* q = data + i + header;
      for (std::size_t k = 0; k < payload; ++k) {
        checksum = static_cast<std::uint8_t>(checksum + q[k]);
      }
      if (checksum != *p) {
        g_errors.push_back(2);
        i += need;
        continue;
      }
    }

    g_results.push_back(static_cast<double>(sum));
    i += need;
  }

  return g_results;
}

const std::vector<int>& errors() {
  return g_errors;
}

}  // namespace core
