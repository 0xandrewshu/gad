// `gad serve` by a gad built in this checkout: the web page and gad from this checkout, both kept up to date while it runs. Vite
// serves the page and reloads it when ui/ changes. When go/ changes, this rebuilds bin/gad, restarts
// `gad serve`, which is only the API here, and reloads the page.

import { execFileSync, spawn } from 'node:child_process'
import path from 'node:path'
import { createInterface } from 'node:readline'
import { parseArgs, styleText } from 'node:util'
import { createLogger, createServer } from 'vite'

const ui = import.meta.dirname
const root = path.dirname(ui)
const goDir = path.join(root, 'go') + path.sep
const usage = `usage: bin/gad serve [--port N] [--api-port N] [--dir plans] [--db path|repo|global]
Ports: this worktree's own, port and api_port under [serve] in .config/gad/config.toml (./bin/wt ports), or --port
for the page's and --api-port for the API's.`

let args
try {
  args = parseArgs({ options: { port: { type: 'string' }, 'api-port': { type: 'string' }, db: { type: 'string' }, dir: { type: 'string' }, help: { type: 'boolean', short: 'h' } } }).values
  if (args.port !== undefined) checkPort('--port', args.port)
  if (args['api-port'] !== undefined) checkPort('--api-port', args['api-port'])
} catch (err) {
  console.error(`${err.message}\n${usage}`)
  process.exit(2)
}
if (args.help) {
  console.log(usage)
  process.exit()
}

// The ports are fixed, so a worktree's addresses never change.
let uiPort, apiPort
try {
  // It prints the [serve] lines of the checkout's config.toml, giving it ports first if it has none.
  const mine = execFileSync('./bin/wt', ['ports'], { cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] })
  const serve = (key) => mine.match(new RegExp(`^${key} = (\\d+)$`, 'm'))?.[1]
  uiPort = checkPort('serve.port', args.port ?? serve('port'))
  apiPort = checkPort('serve.api_port', args['api-port'] ?? serve('api_port'))
} catch (err) {
  console.error(err.message)
  process.exit(1)
}

const api = prefixed('blueBright', '[api]')
const page = prefixed('greenBright', '[ui ]') // as wide as [api]
let gad // the running `gad serve`
let serving = false // gad has its port
let started = false // the first build and start are done
let stopping = false // asked to stop: start nothing more
const builds = new Set() // the makes running
let failure // why the last build or start failed, as Vite's error overlay takes it

// Everything in go/ can end up in the binary (SQL, schemas, help text), except tests and the built page.
const inBinary = (file) => file.startsWith(goDir) && !/^web[/\\]dist[/\\]|_test\.go$|(^|[/\\])testdata[/\\]/.test(file.slice(goDir.length))
let timer
let updating = false
let again = false

// Vite restarts its server when its config changes, and calls configureServer for each one.
let server
const withGad = {
  name: 'gad',
  configureServer(s) {
    server = s
    s.watcher.add(goDir)
    s.watcher.on('all', (_event, file) => {
      if (!started || !inBinary(path.resolve(file))) return
      clearTimeout(timer)
      timer = setTimeout(update, 200) // a checkout or a formatter changes many files at once
    })
    // A page opened or reloaded while the build is broken shows why.
    s.ws.on('connection', () => failure && s.ws.send(failure))
    // As gad's page port does (go/web/web.go): where the page finds the API, and no API here.
    s.middlewares.use('/config.json', (_req, res) => {
      res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' })
      res.end(JSON.stringify({ api_port: apiPort }))
    })
    s.middlewares.use('/api', (_req, res) => {
      res.writeHead(404, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({ error: `the API is on port ${apiPort}` }))
    })
  },
}

const vite = await createServer({
  root: ui,
  plugins: [withGad],
  customLogger: createLogger('info', { allowClearScreen: false, console: page }),
  server: {
    host: '127.0.0.1',
    port: uiPort,
    strictPort: true,
    // As in gad's own policy (go/web/web.go): a plan's images can't call other sites.
    headers: { 'Content-Security-Policy': `img-src 'self' data: http://127.0.0.1:${apiPort} http://localhost:${apiPort}` },
  },
})
// Exits once gad and any build have stopped, so the ports and files are free for the next run. Ctrl-C can
// arrive twice, from the terminal and from the gad that runs this.
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  process.on(signal, async () => {
    if (stopping) return
    stopping = true
    const ended = [...builds].map((make) => new Promise((resolve) => make.on('close', resolve)))
    for (const make of builds) make.kill()
    await Promise.all([stop(), ...ended])
    process.exit()
  })
}
process.on('exit', () => gad?.kill())

// The page's port first, so that a second one fails before it builds anything.
try {
  await vite.listen()
} catch (err) {
  page.error(err.message)
  process.exit(1)
}
try {
  await build()
  await start()
} catch (err) {
  await unlessStopping()
  api.error(err.message)
  process.exit(1)
}
started = true
server.ws.send({ type: 'full-reload' }) // a page opened before gad was up
page.log(`Open http://127.0.0.1:${uiPort} (Ctrl-C to stop)`)

async function update() {
  if (updating) {
    again = true
    return
  }
  updating = true
  do {
    again = false
    api.log('go/ changed: rebuilding gad')
    try {
      await build() // the old gad keeps answering until this one is built
      await stop()
      await unlessStopping()
      await start()
      failure = undefined
      server.ws.send({ type: 'full-reload' })
    } catch (err) {
      await unlessStopping()
      api.error(err.message)
      failure = { type: 'error', err: { message: err.message, stack: '' } }
      server.ws.send(failure)
    }
  } while (again)
  updating = false
}

/** Builds bin/gad. It embeds the page as `make ui` last built it, which dev mode doesn't use. */
async function build() {
  await unlessStopping()
  await buildGad()
  await unlessStopping()
}

/** Never returns once this was asked to stop: the signal handler exits. */
function unlessStopping() {
  return stopping ? new Promise(() => {}) : undefined
}

function track(make) {
  builds.add(make)
  make.on('close', () => builds.delete(make))
  return make
}

function buildGad() {
  return new Promise((resolve, reject) => {
    const make = track(spawn('make', ['-s', 'gad'], { cwd: root, stdio: ['ignore', 'pipe', 'pipe'] }))
    createInterface({ input: make.stdout }).on('line', api.log)
    let out = ''
    make.stderr.on('data', (d) => (out += d))
    make.on('error', reject)
    make.on('close', (code) => (code === 0 ? resolve() : reject(new Error(`gad didn't build:\n${out.trim()}`))))
  })
}

/** Starts `gad serve`, and waits until it says it's serving. */
function start() {
  return new Promise((resolve, reject) => {
    const given = ['db', 'dir'].flatMap((name) => (args[name] === undefined ? [] : [`--${name}`, args[name]]))
    // In the directory this was run in, so relative paths mean the same. GAD_SERVE_PLAIN: no dev server of its own.
    const child = spawn(path.join(root, 'bin/gad'), ['serve', '--api-port', String(apiPort), ...given], {
      env: { ...process.env, GAD_SERVE_PLAIN: '1', GAD_SERVE_DEV_PAGE_PORT: String(uiPort) },
      stdio: ['ignore', 'ignore', 'pipe'],
    })
    gad = child
    let out = ''
    createInterface({ input: child.stderr }).on('line', (line) => {
      if (serving) return api.error(line.replace(/^\[api\] /, '')) // api adds the tag, in color
      out += line + '\n'
      const m = line.match(/^\[api\] Serving (.*) on port \d+$/)
      if (!m) return
      serving = true
      api.log(`Serving ${m[1]} on port ${apiPort}`)
      resolve()
    })
    child.on('error', reject)
    child.on('close', () => {
      if (serving && gad === child) api.error('gad serve stopped by itself; a change in go/ starts it again')
      serving = false
      if (gad === child) gad = undefined
      // Does nothing once it was serving.
      reject(new Error(out.includes('is in use')
        ? `Port ${apiPort} is in use: stop what has it, such as another gad serve. ${out.trim()}`
        : `gad serve stopped:\n${out.trim()}`))
    })
  })
}

function stop() {
  const old = gad
  if (!old) return
  gad = undefined
  serving = false
  return new Promise((resolve) => {
    old.on('close', resolve)
    old.kill()
  })
}

/** A console that starts every line with a tag, in color on a terminal (unless NO_COLOR is set). */
function prefixed(color, tag) {
  const on = (method, stream) => (text) => {
    const start = styleText(color, tag, { stream })
    console[method](String(text).replace(/^/gm, `${start} `))
  }
  return { log: on('log', process.stdout), warn: on('warn', process.stderr), error: on('error', process.stderr) }
}

function checkPort(name, value) {
  if (!/^\d+$/.test(value) || value < 1 || value > 65535) throw new Error(`${name} ${value}: want 1 to 65535`)
  return Number(value)
}
