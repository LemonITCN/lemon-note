#!/usr/bin/env python3
"""从主图标 scripts/brand/icon.svg 生成 Lemon Note 各端的图标，改了主图标后在 macOS 上运行一次并提交结果：

    python3 scripts/brand/gen-brand.py

需要 rsvg-convert（librsvg）与 magick（ImageMagick 7）。会写：
  网页版 favicon、托盘版（带界面服务端）的源图标与页面里的标志、Linux 客户端打包图标、
  macOS 客户端 1024 图标（按系统图标网格留白、带投影）、Windows 客户端 .ico、
  Windows / Linux 客户端运行时现画标志的代码（标记段之间）、安卓自适应图标前景与单色层、iOS 图标。
最后调用 scripts/gen-icons.sh 生成托盘版全部尺寸。
"""
import os
import re
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, '..', '..'))
sys.path.insert(0, HERE)
import brandkit as bk  # noqa: E402


def p(*a):
    return os.path.join(ROOT, *a)


def write(path, text):
    with open(path, 'w', encoding='utf-8') as f:
        f.write(text)
    print('写入', os.path.relpath(path, ROOT))


def run(*cmd):
    subprocess.run(cmd, check=True)


def replace_between(path, begin, end, lines, indent):
    s = open(path, encoding='utf-8').read()
    i, j = s.index(begin), s.index(end)
    i = s.index('\n', i) + 1
    j = s.rindex('\n', 0, j) + 1
    body = ''.join(indent + ln + '\n' for ln in lines)
    write(path, s[:i] + body + s[j:])


def main():
    bg, prims = bk.load(os.path.join(HERE, 'icon.svg'))
    color = bg.fill
    tmp = tempfile.mkdtemp()

    full64 = bk.svg_of(color, prims, view=64)
    # 网页版、Linux 客户端、托盘版源图标：64 视图框的满幅圆角图标
    write(p('lemon-note-console/public/favicon.svg'), full64 + '\n')
    write(p('lemon-note-desktop/linux/packaging/cn.lemonit.LemonNote.svg'), full64 + '\n')

    # 托盘版状态页里的标志
    html = p('lemon-note-service/cmd/lemon-note-gui/ui/index.html')
    s = open(html, encoding='utf-8').read()
    s2 = re.sub(r'<svg class="logo"[^>]*>.*?</svg>', full64.replace('<svg ', '<svg class="logo" aria-hidden="true" ', 1), s, count=1, flags=re.S)
    if s2 != s:
        write(html, s2)

    # macOS 菜单栏模板图标：透明底单色剪影（缝挖空），gen-icons.sh 用
    write(os.path.join(HERE, 'menubar-template.svg'), bk.svg_transparent(color, prims, art_scale=1.16, mono='#000') + '\n')

    # macOS 客户端：1024 画布里 824 的圆角方块 + 柔和投影
    full = os.path.join(tmp, 'full.svg')
    open(full, 'w').write(bk.svg_of(color, prims))
    run('rsvg-convert', '-w', '824', '-h', '824', full, '-o', os.path.join(tmp, 'body.png'))
    out = p('lemon-note-desktop/macos/Packaging/AppIcon-1024.png')
    run('magick', '-size', '1024x1024', 'xc:none',
        '(', os.path.join(tmp, 'body.png'), '-background', 'black', '-shadow', '35x14+0+10', ')', '-geometry', '+82+96', '-composite',
        os.path.join(tmp, 'body.png'), '-geometry', '+100+100', '-composite', '-strip', out)
    print('写入', os.path.relpath(out, ROOT))

    # Windows 客户端 .ico（16–256）
    sizes = [16, 20, 24, 32, 40, 48, 64, 128, 256]
    pngs = []
    for n in sizes:
        f = os.path.join(tmp, f'ico-{n}.png')
        run('rsvg-convert', '-w', str(n), '-h', str(n), full, '-o', f)
        pngs.append(f)
    ico = p('lemon-note-desktop/windows/Resources/LemonNote.ico')
    run('magick', *pngs, ico)
    print('写入', os.path.relpath(ico, ROOT))

    # 运行时现画标志的代码（.ico 不在时的后备、Linux 托盘）
    replace_between(p('lemon-note-desktop/windows/Controls/Dialog.cs'), '// brand:begin', '// brand:end', bk.csharp_draw(color, prims), ' ' * 12)
    replace_between(p('lemon-note-desktop/linux/src/core/icons.rs'), '// brand:begin', '// brand:end', bk.rust_draw(color, prims), ' ' * 4)

    # 安卓自适应图标：背景色、前景、单色层（主题图标）
    res = p('lemon-note-mobile/android/app/src/main/res')
    write(os.path.join(res, 'drawable/ic_launcher_fg.xml'), bk.android_vector(color, prims))
    write(os.path.join(res, 'drawable/ic_launcher_mono.xml'), bk.android_vector(color, prims, mono='#000000'))
    themes = os.path.join(res, 'values/themes.xml')
    s = open(themes, encoding='utf-8').read()
    write(themes, re.sub(r'(<color name="launcher_bg">)#[0-9A-Fa-f]{6}(</color>)', r'\g<1>' + color.upper() + r'\2', s))

    # iOS：满幅直角方底（系统自己加圆角）
    sq = os.path.join(tmp, 'square.svg')
    open(sq, 'w').write(bk.svg_of(color, prims, square=True))
    ios = p('lemon-note-mobile/ios/LemonNote/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png')
    run('rsvg-convert', '-w', '1024', '-h', '1024', sq, '-o', os.path.join(tmp, 'ios.png'))
    run('magick', os.path.join(tmp, 'ios.png'), '-background', color, '-alpha', 'remove', '-alpha', 'off', '-strip', ios)
    print('写入', os.path.relpath(ios, ROOT))

    # 托盘版（带界面服务端）全部尺寸
    run('bash', p('scripts/gen-icons.sh'))


if __name__ == '__main__':
    main()
