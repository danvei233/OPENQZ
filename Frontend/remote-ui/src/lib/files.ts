export const nav = [
  ['快速访问', 'star'],
  ['桌面', 'pc'],
  ['下载', 'cloud'],
  ['文档', 'document-text'],
  ['图片', 'image'],
  ['bak1104010214', 'folder'],
  ['LogInfo', 'folder'],
  ['pingbot', 'folder'],
  ['vhd', 'folder'],
  ['此电脑', 'laptop'],
  ['母鸡系统盘 (C:)', 'drive'],
  ['系统盘 (D:)', 'drive'],
  ['母鸡2 (E:)', 'drive'],
  ['母鸡数据盘 (F:)', 'drive'],
  ['网络', 'globe'],
  ['DANVEI', 'pc'],
  ['TIANXING', 'pc'],
  ['tsclient', 'pc'],
]
const images = [
  '11',
  'centos7.9',
  'centos8',
  'debian12.5',
  'sb2022',
  'ubuntu20.04',
  'ubuntu22.04',
  'windows11',
  'windows2022',
]
const times = [
  '2025/11/14 20:39',
  '2025/11/17 21:19',
  '2025/11/17 21:23',
  '2025/11/17 21:11',
  '2025/11/14 21:19',
  '2025/11/17 20:44',
  '2025/12/9 15:55',
  '2026/1/22 1:37',
  '2025/4/7 9:08',
]
export function file(
  name: string,
  kind = '文本文档',
  icon = 'document-text',
  size = '1 KB',
  date = '2026/12/13 19:59',
) {
  return { name, kind, icon, size, date }
}
const vhd = images.flatMap((s, i) => [
  file(
    s + '.vhdx',
    '硬盘映像文件',
    'drive',
    ((i + 1) * 1598720).toLocaleString('en-US') + ' KB',
    times[i],
  ),
  file(s + '.vhdx.meta.json', 'JSON 文件', 'document-text'),
])
vhd.splice(
  6,
  0,
  file(
    'Clash.Verge_2.4.7_x64-setup.exe',
    '应用程序',
    'apps',
    '38,301 KB',
    '2026/5/8 21:21',
  ),
)
vhd.splice(
  9,
  0,
  file(
    'OpenSSH-Win64-v10.4.0.0.msi',
    'Windows Installer 程序包',
    'toolbox',
    '4,502 KB',
    '2026/12/10 22:34',
  ),
)
vhd.splice(
  14,
  0,
  file(
    'ubuntu22.04.rar',
    'RAR 压缩文件',
    'notebook',
    '783,921 KB',
    '2026/11/27 15:11',
  ),
)
vhd.splice(
  17,
  0,
  file('ubuntu22.04.vhdx.odl'),
  file(
    'windows10.rar',
    'RAR 压缩文件',
    'notebook',
    '1,024,768 KB',
    '2026/5/9 21:26',
  ),
)
vhd.splice(
  21,
  0,
  file(
    'windows2022.rar',
    'RAR 压缩文件',
    'notebook',
    '2,127,305 KB',
    '2026/12/11 4:16',
  ),
)
vhd.push(
  file(
    'XTerminal-4.3.7-win-x64-installer.exe',
    '应用程序',
    'terminal',
    '56,021 KB',
    '2026/2/14 5:16',
  ),
  file(
    '企业版受控(20251209).exe',
    '应用程序',
    'shield-checkmark',
    '2,022 KB',
    '2026/1/4 2:20',
  ),
)
// Keep enough real rows below the original screenshot for tall portrait displays.
const archiveSystems = [
  'almalinux8',
  'almalinux9',
  'almalinux10',
  'alpine3.20',
  'alpine3.21',
  'archlinux',
  'centos-stream9',
  'centos-stream10',
  'debian10',
  'debian11',
  'debian12',
  'debian13',
  'fedora40',
  'fedora41',
  'fedora42',
  'freebsd14',
  'kali-linux',
  'linuxmint22',
  'opensuse15.6',
  'oraclelinux9',
  'rockylinux8',
  'rockylinux9',
  'rockylinux10',
  'ubuntu18.04',
  'ubuntu22.04-server',
  'ubuntu24.04',
  'ubuntu24.10',
  'ubuntu25.04',
  'windows10-ltsc',
  'windows11-24h2',
  'windows2016',
  'windows2019',
  'windows2025',
  'winpe',
  'wsl-debian',
  'wsl-ubuntu',
]
archiveSystems.forEach((system, i) => {
  const date =
    '2026/' +
    (1 + Math.floor(i / 4)) +
    '/' +
    (10 + (i % 13)) +
    ' 12:' +
    String(11 + i)
  vhd.push(
    file(
      system + '.vhdx',
      '硬盘映像文件',
      'drive',
      ((i + 3) * 195584).toLocaleString('en-US') + ' KB',
      date,
    ),
    file(
      system + '.vhdx.meta.json',
      'JSON 文件',
      'document-text',
      '1 KB',
      date,
    ),
  )
})
export function folder(n: string) {
  return file(n, '文件夹', 'folder', '')
}
export function fileSystem(): Record<string, ReturnType<typeof file>[]> {
  return {
    vhd: vhd.map((f) => ({ ...f })),
    此电脑: nav.slice(10, 14).map(([n]) => file(n, '本地磁盘', 'drive', '')),
    '母鸡系统盘 (C:)': [
      'Program Files',
      'Users',
      'Windows',
      'bak1104010214',
      'LogInfo',
      'pingbot',
      'vhd',
    ].map(folder),
    快速访问: nav.slice(1, 9).map(([n]) => folder(n)),
    网络: nav.slice(15).map(([n]) => folder(n)),
    下载: vhd.filter((f) => f.name.endsWith('.exe')),
    桌面: [folder('vhd'), file('说明.txt')],
    文档: [file('说明.txt')],
    图片: [file('Windows.jpg', 'JPG 文件', 'image', '165 KB')],
  }
}
