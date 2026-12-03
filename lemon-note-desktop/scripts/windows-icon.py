#!/usr/bin/env python3
"""
生成 Windows 客户端的程序图标 lemon-note-desktop/windows/Resources/LemonNote.ico。

图形与网页版的 lemon-note-console/public/favicon.svg 相同（64×64 视图框：深色圆角方块 + 柠檬黄的柠檬 + 一道深色叶脉），
不依赖第三方库：柠檬填充按 4×4 超采样算覆盖率，叶脉按到线段的距离算覆盖率，16–256 各尺寸单独渲染，写成 ICO
（256 用 PNG 压缩，其余用 32 位 BMP）。改了 favicon.svg 时同步改下面的形状并重新运行：

    python3 lemon-note-desktop/scripts/windows-icon.py
"""
import math
import os
import struct
import sys
import zlib

BG = (0x1F, 0x23, 0x28)
FG = (0xE8, 0xD4, 0x4D)
RADIUS = 14.0
VEIN_W = 2.4
SIZES = [16, 20, 24, 32, 40, 48, 64, 128, 256]


def cubic(p0, p1, p2, p3, n=24):
    pts = []
    for i in range(1, n + 1):
        t = i / n
        a, b, c, d = (1 - t) ** 3, 3 * (1 - t) ** 2 * t, 3 * (1 - t) * t * t, t ** 3
        pts.append((a * p0[0] + b * p1[0] + c * p2[0] + d * p3[0], a * p0[1] + b * p1[1] + c * p2[1] + d * p3[1]))
    return pts


def lemon_polygon():
    # <path d="M20 44c-4-12 2-24 14-26 7-1 12 3 12 3s1 8-4 15c-6 8-15 11-22 8z"/>（相对坐标展开成绝对坐标）
    pts = [(20, 44)]
    cur = (20, 44)
    def rel_c(c1, c2, e):
        nonlocal cur
        p1 = (cur[0] + c1[0], cur[1] + c1[1])
        p2 = (cur[0] + c2[0], cur[1] + c2[1])
        p3 = (cur[0] + e[0], cur[1] + e[1])
        pts.extend(cubic(cur, p1, p2, p3))
        cur = p3
        return p2
    last_c2 = rel_c((-4, -12), (2, -24), (14, -26))
    last_c2 = rel_c((7, -1), (12, 3), (12, 3))
    # s1 8-4 15：第一个控制点是上一个第二控制点的对称点
    refl = (2 * cur[0] - last_c2[0], 2 * cur[1] - last_c2[1])
    p2 = (cur[0] + 1, cur[1] + 8)
    p3 = (cur[0] - 4, cur[1] + 15)
    pts.extend(cubic(cur, refl, p2, p3))
    cur = p3
    rel_c((-6, 8), (-15, 11), (-22, 8))
    return pts


POLY = lemon_polygon()
VEIN = cubic((22, 42), (28, 36), (34, 30), (42, 23), 24)
VEIN = [(22, 42)] + VEIN


def inside(px, py):
    c = False
    n = len(POLY)
    j = n - 1
    for i in range(n):
        xi, yi = POLY[i]
        xj, yj = POLY[j]
        if (yi > py) != (yj > py) and px < (xj - xi) * (py - yi) / (yj - yi) + xi:
            c = not c
        j = i
    return c


def seg_dist(px, py, a, b):
    ax, ay = a
    bx, by = b
    dx, dy = bx - ax, by - ay
    l2 = dx * dx + dy * dy
    t = 0.0 if l2 == 0 else max(0.0, min(1.0, ((px - ax) * dx + (py - ay) * dy) / l2))
    cx, cy = ax + t * dx - px, ay + t * dy - py
    return math.sqrt(cx * cx + cy * cy)


def round_rect_sd(px, py):
    qx = abs(px - 32) - (32 - RADIUS)
    qy = abs(py - 32) - (32 - RADIUS)
    ox, oy = max(qx, 0.0), max(qy, 0.0)
    return math.sqrt(ox * ox + oy * oy) + min(max(qx, qy), 0.0) - RADIUS


def render(size):
    u = 64.0 / size
    half = max(VEIN_W / 2, 0.55 * u)
    out = bytearray()
    for y in range(size):
        for x in range(size):
            px, py = (x + 0.5) * u, (y + 0.5) * u
            a_bg = min(1.0, max(0.0, 0.5 - round_rect_sd(px, py) / u))
            if a_bg <= 0:
                out += b"\0\0\0\0"
                continue
            hits = 0
            for sy in range(4):
                for sx in range(4):
                    if inside((x + (sx + 0.5) / 4) * u, (y + (sy + 0.5) / 4) * u):
                        hits += 1
            a_fg = hits / 16.0
            d = min(seg_dist(px, py, VEIN[i], VEIN[i + 1]) for i in range(len(VEIN) - 1))
            a_vein = min(1.0, max(0.0, (half - d) / u + 0.5)) * a_fg
            a_fg = a_fg - a_vein
            rgb = [round(FG[i] * a_fg + BG[i] * (1 - a_fg)) for i in range(3)]
            out += bytes(rgb) + bytes([round(a_bg * 255)])
    return bytes(out)


def png(size, rgba):
    raw = b"".join(b"\0" + rgba[y * size * 4:(y + 1) * size * 4] for y in range(size))

    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xFFFFFFFF)

    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")


def bmp(size, rgba):
    header = struct.pack("<IiiHHIIiiII", 40, size, size * 2, 1, 32, 0, 0, 0, 0, 0, 0)
    rows = []
    for y in range(size - 1, -1, -1):
        row = bytearray()
        for x in range(size):
            i = (y * size + x) * 4
            r, g, b, a = rgba[i:i + 4]
            row += bytes([b, g, r, a])
        rows.append(bytes(row))
    mask_row = b"\0" * (((size + 31) // 32) * 4)
    return header + b"".join(rows) + mask_row * size


def main():
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    dest = os.path.join(root, "windows", "Resources", "LemonNote.ico")
    images = []
    for s in SIZES:
        rgba = render(s)
        images.append((s, png(s, rgba) if s >= 256 else bmp(s, rgba)))
        print("  %d×%d" % (s, s), file=sys.stderr)
    offset = 6 + 16 * len(images)
    head = struct.pack("<HHH", 0, 1, len(images))
    entries = b""
    for s, data in images:
        entries += struct.pack("<BBBBHHII", s % 256, s % 256, 0, 0, 1, 32, len(data), offset)
        offset += len(data)
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    with open(dest, "wb") as f:
        f.write(head + entries + b"".join(d for _, d in images))
    print("写入 " + dest)


if __name__ == "__main__":
    main()
