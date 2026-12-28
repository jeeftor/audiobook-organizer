import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { once } from 'node:events'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

export type TestServer = {
  origin: string
  token: string
  url: string
  stop: () => Promise<void>
}

const repoRoot = new URL('../../..', import.meta.url).pathname
const serverURLPattern = /^(http:\/\/127\.0\.0\.1:\d+\/(?:\?token=[a-f0-9]+)?)\r?\n/m

export async function startTestServer({
  noToken = false,
  configPath,
  browseRoots = [],
}: { noToken?: boolean; configPath?: string; browseRoots?: string[] } = {}): Promise<TestServer> {
  const args = ['run', '.', 'web', '--host', '127.0.0.1', '--port', '0', '--no-open']
  if (noToken) {
    args.push('--no-token')
  }
  if (configPath) {
    args.push('--config', configPath)
  }
  for (const root of browseRoots) {
    args.push('--browse-root', root)
  }
  const child = spawn('go', args, {
    cwd: repoRoot,
    env: {
      ...process.env,
      GOCACHE: join(tmpdir(), 'audiobook-organizer-go-build'),
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })

  let output = ''
  const startup = new Promise<TestServer>((resolve, reject) => {
    const timeout = setTimeout(() => {
      reject(new Error(`Timed out waiting for web server URL.\n${output}`))
    }, 45_000)

    child.once('error', reject)
    child.once('exit', (code, signal) => {
      reject(new Error(`Web server exited before startup: code=${code} signal=${signal}\n${output}`))
    })

    child.stdout.on('data', (chunk: Buffer) => {
      output += chunk.toString()
      const match = output.match(serverURLPattern)
      if (!match) {
        return
      }
      clearTimeout(timeout)
      const url = new URL(match[1])
      resolve({
        origin: url.origin,
        token: url.searchParams.get('token') ?? '',
        url: url.href,
        stop: () => stopServer(child),
      })
    })

    child.stderr.on('data', (chunk: Buffer) => {
      output += chunk.toString()
    })
  })

  return startup
}

async function stopServer(child: ChildProcessWithoutNullStreams): Promise<void> {
  if (child.exitCode !== null || child.killed) {
    return
  }

  child.kill('SIGTERM')
  await Promise.race([
    once(child, 'exit'),
    new Promise<void>((resolve) => {
      setTimeout(() => {
        if (child.exitCode === null) {
          child.kill('SIGKILL')
        }
        resolve()
      }, 5_000)
    }),
  ])
}
