// The F-12 gate, run by hand: the frontend's own Echo and Pusher bundles
// connect to the Go Reverb server, subscribe to a team's private channel, and
// print the event they receive.
//
//   go build -o /tmp/coolify . && \
//     REVERB_APP_ID=coolify REVERB_APP_KEY=coolify REVERB_APP_SECRET=secret \
//     REVERB_SERVER_HOST=127.0.0.1 REVERB_SERVER_PORT=6001 \
//     /tmp/coolify reverb:start --host=127.0.0.1 --port=6001 &
//   node go/events/testdata/f12/echo_gate.mjs "$PWD" 127.0.0.1 6001 coolify secret
//
// The script answers Echo's channel authorization request with the same
// signature the application returns, then publishes App\Events\TestEvent
// through Reverb's signed HTTP API, as the application's broadcaster does. A
// listener declared as "TestEvent" receives it because Echo's App.Events
// namespace turns that name into App\Events\TestEvent. The Go tests
// (go/tests/feature/f12_broadcast_test.go, go/events/f12_parity_test.go) cover
// the application side of the same exchange.
import crypto from 'node:crypto';
import fs from 'node:fs';
import vm from 'node:vm';

const [, , repo, host, port, key, secret] = process.argv;
if (!repo || !host || !port || !key || !secret) {
  console.error('usage: echo_gate.mjs <repo> <host> <port> <key> <secret>');
  process.exit(2);
}

const location = { protocol: 'http:', hostname: host, host: `${host}:${port}` };
const document = {
  location,
  visibilityState: 'visible',
  addEventListener() {},
  removeEventListener() {},
  querySelector() { return null; },
  createElement() { return { setAttribute() {}, style: {} }; },
  head: { appendChild() {} },
  body: { appendChild() {} },
};
Object.assign(globalThis, { window: globalThis, self: globalThis, location, document });
Object.defineProperty(globalThis, 'navigator', { value: { userAgent: 'node' }, configurable: true });

vm.runInThisContext(fs.readFileSync(`${repo}/public/js/pusher.js`, 'utf8'), { filename: 'pusher.js' });
vm.runInThisContext(fs.readFileSync(`${repo}/public/js/echo.js`, 'utf8'), { filename: 'echo.js' });

function grant(socketId, channel) {
  const signature = crypto.createHmac('sha256', secret).update(`${socketId}:${channel}`).digest('hex');

  return `${key}:${signature}`;
}

// Echo authorizes a private channel over XMLHttpRequest in the browser.
globalThis.XMLHttpRequest = class {
  open(method, url) { this.method = method; this.url = url; }
  setRequestHeader() {}
  send(body) {
    const form = new URLSearchParams(body);
    this.status = 200;
    this.readyState = 4;
    this.responseText = JSON.stringify({ auth: grant(form.get('socket_id'), form.get('channel_name')) });
    setTimeout(() => this.onreadystatechange && this.onreadystatechange(), 0);
  }
};

const EchoConstructor = typeof Echo === 'function' ? Echo : Echo.default;
const echo = new EchoConstructor({
  broadcaster: 'reverb',
  key,
  wsHost: host,
  wsPort: port,
  wssPort: port,
  forceTLS: false,
  enabledTransports: ['ws'],
  disableStats: true,
});

async function publish() {
  const body = JSON.stringify({
    name: 'App\\Events\\TestEvent',
    channels: ['private-team.1'],
    data: JSON.stringify({ teamId: 1 }),
  });
  const query = new URLSearchParams({
    auth_key: key,
    auth_timestamp: Math.floor(Date.now() / 1000).toString(),
    auth_version: '1.0',
    body_md5: crypto.createHash('md5').update(body).digest('hex'),
  });
  const path = '/apps/coolify/events';
  const toSign = ['POST', path, query.toString()].join('\n');
  query.set('auth_signature', crypto.createHmac('sha256', secret).update(toSign).digest('hex'));

  const response = await fetch(`http://${host}:${port}${path}?${query}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body,
  });
  if (!response.ok) {
    console.error(`publish failed: ${response.status} ${await response.text()}`);
    process.exit(1);
  }
}

const timer = setTimeout(() => {
  console.error('no event within 10 seconds');
  process.exit(1);
}, 10000);

echo.private('team.1').listen('TestEvent', (payload) => {
  clearTimeout(timer);
  console.log(JSON.stringify({ received: payload }));
  process.exit(0);
});

echo.private('team.1').subscribed(publish);
