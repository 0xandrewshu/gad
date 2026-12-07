// `gad serve` by a gad built in this checkout: the web page and gad from this checkout, both kept up to date while it runs. Vite
// serves the page and reloads it when ui/ changes. When go/ changes, this rebuilds bin/gad, restarts
// `gad serve`, which answers /api/ behind Vite, and reloads the page.

import { execFileSync, spawn } from 'node:child_process'
import path from 'node:path'
import { createInterface } from 'node:readline'
import { parseArgs, parseEnv, styleText } from 'node:util'
import { createLogger, createServer } from 'vite'

const ui = import.meta.dirname
const root = path.dirname(ui)
const goDir = path.join(root, 'go') + path.sep
const usage = `usage: bin/gad serve [--port N] [--dir plans] [--db path|repo]
Ports: this worktree's own, from .config/gad/env (./bin/wt ports); $GAD_UI_PORT, or --port, and $GAD_API_PORT override them.`

let args
try {
  args = parseArgs({ options: { port: { type: 'string' }, db: { type: 'string' }, dir: { type: 'string' }, help: { type: 'boolean', short: 'h' } } }).values
  if (args.port !== undefined) checkPort('--port', args.port)
} catch (err) {
  console.error(`${err.message}\n${usage}`)
  process.exit(2)
}
if (args.help) {
  console.log(usage)
  process.exit()
}

// Both ports are fixed, so a worktree's addresses never change.
let uiPort, gadPort
try {
  const mine = parseEnv(execFileSync('./bin/wt', ['ports'], { cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] }))
  uiPort = checkPort('GAD_UI_PORT', args.port ?? (process.env.GAD_UI_PORT || mine.GAD_UI_PORT))
  gadPort = checkPort('GAD_API_PORT', process.env.GAD_API_PORT || mine.GAD_API_PORT)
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
const inBinary = (file) => file.startsWith(goDir) && !/^api[/\\]dist[/\\]|_test\.go$|(^|[/\\])testdata[/\\]/.test(file.slice(goDir.length))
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
    // While gad is down, another program could have its port: don't pass that one's answers on.
    s.middlewares.use('/api', (_req, res, next) => {
      if (serving) return next()
      res.writeHead(503, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({ error: "gad isn't running: see the output of gad serve" }))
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
    // As in gad's own policy (go/api/static.go): a plan's images can't call other sites.
    headers: { 'Content-Security-Policy': "img-src 'self' data:" },
    // gad refuses any Host but its own: changeOrigin sends that one.
    proxy: { '/api': { target: `http://127.0.0.1:${gadPort}`, changeOrigin: true } },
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

/** Builds bin/gad, and first the page it embeds, if that's missing or out of date. */
async function build() {
  await unlessStopping()
  await buildPage()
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

/**
 * The page gad shows on its own port. The one Vite serves doesn't need it, so a failure is only
 * reported, and gad embeds the last one that built, if any.
 */
function buildPage() {
  return new Promise((resolve) => {
    // Vite's dev server set NODE_ENV to development here, which would build React's development version.
    const env = { ...process.env, NODE_ENV: 'production' }
    const make = track(spawn('make', ['-s', 'go/api/dist/index.html'], { cwd: root, env, stdio: ['ignore', 'pipe', 'pipe'] }))
    createInterface({ input: make.stdout }).on('line', page.log)
    createInterface({ input: make.stderr }).on('line', page.error)
    const failed = (why) => {
      page.error(`The page for port ${gadPort} didn't build (${why}); the live one on port ${uiPort} doesn't need it`)
      resolve()
    }
    make.on('error', (err) => failed(err.message))
    make.on('close', (code) => (code === 0 ? resolve() : failed('see above')))
  })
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
    const child = spawn(path.join(root, 'bin/gad'), ['serve', '--port', String(gadPort), ...given], {
      env: { ...process.env, GAD_SERVE_PLAIN: '1' },
      stdio: ['ignore', 'ignore', 'pipe'],
    })
    gad = child
    let out = ''
    createInterface({ input: child.stderr }).on('line', (line) => {
      if (line.startsWith('[ui ] Open ')) return // gad's own port: the page to open is Vite's
      if (serving) return api.error(line.replace(/^\[api\] /, '')) // api adds the tag, in color
      out += line + '\n'
      const m = line.match(/^\[api\] Serving (.*) on port \d+$/)
      if (!m) return
      serving = true
      api.log(`Serving ${m[1]} on port ${gadPort}`)
      resolve()
    })
    child.on('error', reject)
    child.on('close', () => {
      if (serving && gad === child) api.error('gad serve stopped by itself; a change in go/ starts it again')
      serving = false
      if (gad === child) gad = undefined
      // Does nothing once it was serving.
      reject(new Error(out.includes('is in use')
        ? `Port ${gadPort}, the API's, is in use: stop what has it, such as another gad serve, or set GAD_API_PORT`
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
