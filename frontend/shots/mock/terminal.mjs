// What the mocked terminal WebSocket writes once the app says its size: a
// short shell session with a prompt, `ls -la`, coloured and bold text.

const E = '\u001b['
const reset = `${E}0m`
const bold = (s) => `${E}1m${s}${E}22m`
const dim = (s) => `${E}2m${s}${E}22m`
const fg = (n, s) => `${E}${n}m${s}${E}39m`
const green = (s) => fg(32, s)
const red = (s) => fg(31, s)
const yellow = (s) => fg(33, s)
const blue = (s) => fg(34, s)
const magenta = (s) => fg(35, s)
const cyan = (s) => fg(36, s)

const prompt = (branch = 'feat/order-filters') => `${bold(green('devpad@storefront'))}:${bold(blue('/workspace'))} ${magenta(`(${branch})`)}$ `

export function terminalSession(_cols = 120) {
  const lines = [
    `${prompt()}ls -la`,
    'total 412',
    `drwxr-xr-x  9 devpad devpad   4096 Dec 13 14:02 ${bold(blue('.'))}`,
    `drwxr-xr-x  3 devpad devpad   4096 Dec 11 16:40 ${bold(blue('.devpad'))}`,
    `drwxr-xr-x  8 devpad devpad   4096 Dec 13 13:54 ${bold(blue('.git'))}`,
    '-rw-r--r--  1 devpad devpad    312 Dec  2 11:05 AGENTS.md',
    '-rw-r--r--  1 devpad devpad   1894 Dec 13 12:20 README.md',
    `drwxr-xr-x  2 devpad devpad   4096 Nov 28 10:31 ${bold(blue('docs'))}`,
    `drwxr-xr-x 412 devpad devpad 16384 Dec 10 15:03 ${bold(blue('node_modules'))}`,
    '-rw-r--r--  1 devpad devpad 318442 Dec 10 15:03 package-lock.json',
    '-rw-r--r--  1 devpad devpad    702 Dec 10 15:02 package.json',
    `-rwxr-xr-x  1 devpad devpad    211 Nov  3 08:47 ${bold(green('release.sh'))}`,
    `lrwxrwxrwx  1 devpad devpad     14 Nov  3 08:47 ${bold(cyan('seed'))} -> ${bold(green('tools/seed/run'))}`,
    `drwxr-xr-x  7 devpad devpad   4096 Dec 13 14:02 ${bold(blue('src'))}`,
    `${prompt()}git status --short`,
    `${green('M ')} src/utils/orderFilters.ts`,
    ` ${red('M')} src/api/orders.ts`,
    `${red('??')} docs/order-filters.md`,
    `${prompt()}npm test -- orderFilters`,
    '',
    ` ${E}1;30;46m RUN ${reset} ${cyan('v3.2.4')} ${dim('/workspace')}`,
    '',
    ` ${red('❯')} src/utils/orderFilters.spec.ts ${dim('(12 tests | ')}${red('1 failed')}${dim(')')} ${yellow('31ms')}`,
    `   ${green('✓')} matches ${dim('>')} 0xFF means every status; 1lI|O0o stay apart`,
    `   ${red('×')} matches ${dim('>')} keeps refunded orders when only Refunded is ticked ${yellow('6ms')}`,
    `     ${red('→ expected [] to have a length of 3 but got +0')}`,
    '',
    ` ${E}1;37;41m FAIL ${reset} ${bold('Tests failed.')} ${dim('a !== b, x => y, i <= n, p -> q')}`,
    `${dim(' Test Files ')} ${bold(red('1 failed'))} ${dim('(1)')}`,
    `${dim('      Tests ')} ${bold(red('1 failed'))} ${dim('|')} ${bold(green('11 passed'))} ${dim('(12)')}`,
    prompt(),
  ]
  return lines.join('\r\n')
}
