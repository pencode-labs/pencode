import type { Writable } from 'node:stream';

export type LogLevel = 'DEBUG' | 'INFO' | 'WARN' | 'ERROR';

/** Send diagnostics to stderr. stdout is reserved for PEB frames. */
export function log(level: LogLevel, message: string, target: Writable = process.stderr): void {
  if (!['DEBUG', 'INFO', 'WARN', 'ERROR'].includes(level)) throw new TypeError('Invalid output level');
  const prefix = `[${level}] `;
  target.write(prefix + message.replace(/\r?\n$/, '').replaceAll(/\r?\n/g, '\n' + prefix) + '\n');
}
