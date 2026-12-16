const escape: Record<string, string> = {
  Enter: '\r',
  Tab: '\t',
  Backspace: '\x7f',
  Esc: '\x1b',
  Escape: '\x1b',
  ArrowUp: '\x1b[A',
  ArrowDown: '\x1b[B',
  ArrowRight: '\x1b[C',
  ArrowLeft: '\x1b[D',
  Home: '\x1b[H',
  End: '\x1b[F',
  Insert: '\x1b[2~',
  Delete: '\x1b[3~',
  'Pg Up': '\x1b[5~',
  'Pg Dn': '\x1b[6~',
}
export function encodeKey(key: string, ctrl = false, alt = false) {
  let data = escape[key] ?? key
  if (ctrl && key.length === 1)
    data = String.fromCharCode(key.toUpperCase().charCodeAt(0) & 31)
  return (alt ? '\x1b' : '') + data
}
const home = '/home/demo'
const dirs: Record<string, string[]> = {
  '/': ['bin', 'etc', 'home', 'tmp', 'usr', 'var'],
  '/etc': ['hostname', 'os-release'],
  '/bin': ['bash', 'ls', 'cat', 'pwd'],
  '/home': ['demo'],
  '/home/demo': ['Documents', 'Downloads', 'README.txt'],
  '/home/demo/Documents': ['hello.txt'],
  '/home/demo/Downloads': [],
  '/tmp': [],
  '/var': ['log'],
  '/var/log': [],
  '/usr': ['bin'],
  '/usr/bin': ['env', 'whoami'],
}
const contents: Record<string, string> = {
  '/home/demo/README.txt': 'Local demo shell. Type help to list commands.',
  '/home/demo/Documents/hello.txt': 'Hello, Linux!',
  '/etc/os-release': 'NAME="Ubuntu"\nVERSION="24.04 LTS"',
}
const commands =
  'ls cd pwd cat echo uname whoami hostname id date history clear help exit'.split(
    ' ',
  )
export function demoShell(
  write: (s: string) => void,
  exit: () => void,
  host: string,
  cols: () => number,
) {
  const hostname = host.replace(/[^a-zA-Z0-9._-]/g, '').slice(0, 32) || 'linux'
  const history: string[] = []
  let dir = home,
    line = '',
    at = 0,
    entry = 0,
    insert = true
  const prompt = () => 'demo@' + hostname + ':' + dir.replace(home, '~') + '$ '
  function path(arg: string) {
    const raw = arg.replace(/^~(?=\/|$)/, home)
    const parts: string[] = []
    for (const part of (raw.startsWith('/') ? raw : dir + '/' + raw).split(
      '/',
    )) {
      if (part === '..') parts.pop()
      else if (part && part !== '.') parts.push(part)
    }
    return '/' + parts.join('/')
  }
  function run(raw: string) {
    const [cmd, ...args] = raw.trim().split(/\s+/)
    const arg = args.find((a) => !a.startsWith('-'))
    const target = path(arg || '.')
    switch (cmd) {
      case '':
        return ''
      case 'pwd':
        return dir
      case 'uname':
        return args.length
          ? 'Linux ' + hostname + ' 6.8.0-generic x86_64 GNU/Linux'
          : 'Linux'
      case 'whoami':
        return 'demo'
      case 'hostname':
        return hostname
      case 'id':
        return 'uid=1000(demo) gid=1000(demo) groups=1000(demo)'
      case 'date':
        return new Date().toString()
      case 'help':
        return 'Local demo shell\r\n' + commands.join('  ')
      case 'history':
        return history.map((v, i) => i + 1 + '  ' + v).join('\n')
      case 'clear':
        write('\x1b[2J\x1b[H')
        return ''
      case 'exit':
        exit()
        return ''
      case 'echo':
        return args
          .join(' ')
          .replace(/^(['"])(.*)\1$/, '$2')
          .replace(/\$(HOME|USER|PWD)/g, (_, k) =>
            k === 'HOME' ? home : k === 'USER' ? 'demo' : dir,
          )
      case 'cd': {
        const to = path(arg || home)
        if (!dirs[to]) return 'bash: cd: ' + arg + ': No such directory'
        dir = to
        return ''
      }
      case 'cat':
        return target === '/etc/hostname'
          ? hostname
          : (contents[target] ?? 'cat: ' + (arg || '') + ': No such file')
      case 'ls': {
        const files = dirs[target]
        if (!files)
          return contents[target] !== undefined
            ? target
            : 'ls: cannot access ' + arg
        const long = args.some((a) => /^-\w*l/.test(a))
        const all = args.some((a) => /^-\w*a/.test(a))
        return (all ? ['.', '..', ...files] : files)
          .map((n) => {
            const d = !!dirs[path(target + '/' + n)]
            return (
              (long
                ? (d ? 'drwxr-xr-x' : '-rw-r--r--') + '  1 demo demo  '
                : '') + (d ? '\x1b[94m' + n + '\x1b[0m' : n)
            )
          })
          .join(long ? '\n' : '  ')
      }
      default:
        return 'bash: ' + cmd + ': command not found'
    }
  }
  const put = (value: string) => write(value.replace(/\r?\n/g, '\r\n'))
  function newLine() {
    line = ''
    at = 0
    entry = history.length
    write(prompt())
  }
  function input(data: string) {
    if (!data) return
    if (!data.startsWith('\x1b') && /[\r\n]/.test(data) && data.length > 1) {
      for (const part of data.replace(/\r\n/g, '\r').split(/([\r\n])/))
        input(part)
      return
    }
    const prev = at
    switch (data) {
      case '\r':
      case '\n': {
        write('\r\n')
        if (line.trim()) history.push(line)
        const out = run(line)
        if (out) put(out + '\n')
        if (line.trim() !== 'exit') newLine()
        return
      }
      case '\x03':
        write('^C\r\n')
        newLine()
        return
      case '\x04':
        if (!line) {
          exit()
          return
        }
        break
      case '\x0c':
        write('\x1b[2J\x1b[H' + prompt() + line)
        at = line.length
        return
      case '\x1b[A':
      case '\x1b[B':
        entry = Math.max(
          0,
          Math.min(history.length, entry + (data.endsWith('A') ? -1 : 1)),
        )
        line = history[entry] ?? ''
        at = line.length
        break
      case '\x1b[D':
        at = Math.max(0, at - 1)
        break
      case '\x1b[C':
        at = Math.min(line.length, at + 1)
        break
      case '\x1b[H':
      case '\x01':
        at = 0
        break
      case '\x1b[F':
      case '\x05':
        at = line.length
        break
      case '\x1b[2~':
        insert = !insert
        return
      case '\x1b[3~':
        line = line.slice(0, at) + line.slice(at + 1)
        break
      case '\x7f':
      case '\b':
        if (at) {
          line = line.slice(0, at - 1) + line.slice(at)
          at--
        }
        break
      case '\x15':
        line = line.slice(at)
        at = 0
        break
      case '\t': {
        const word = line.slice(0, at).split(/\s/).pop()!
        const possible = (word === line ? commands : dirs[dir]).filter((v) =>
          v.startsWith(word),
        )
        if (possible.length === 1) {
          const text =
            possible[0].slice(word.length) +
            (dirs[path(possible[0])] ? '/' : ' ')
          input(text)
          return
        }
        if (possible.length) {
          write('\r\n' + possible.join('  ') + '\r\n' + prompt() + line)
          at = line.length
        }
        return
      }
      default:
        if (/[\x00-\x1f\x7f]/.test(data)) return
        if (line.length > 4096) return
        line =
          line.slice(0, at) + data + line.slice(at + (insert ? 0 : data.length))
        at += data.length
    }
    const width = Math.max(1, cols()),
      up = Math.floor((prompt().length + prev) / width)
    const end = Math.floor((prompt().length + line.length) / width)
    const target = Math.floor((prompt().length + at) / width)
    const ascend = (n: number) => (n > 0 ? '\x1b[' + n + 'A' : '')
    write(
      '\r' +
        ascend(up) +
        '\x1b[J' +
        prompt() +
        line +
        ((line.length + prompt().length) % width === 0 ? '\r\n' : '') +
        ascend(end - target) +
        '\x1b[' +
        (((prompt().length + at) % width) + 1) +
        'G',
    )
  }
  newLine()
  return input
}
