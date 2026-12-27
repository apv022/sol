// A relay is a transport choice. Neither an app hint nor a hostname can select it.
import { html } from '/sol.js';

export const isRelay = mode => ['nostr', 'nostr-public', 'nostr-private'].includes(mode);
export function access(mode) {
  if (mode === 'nostr') return 'Nostr · Reads and writes';
  if (mode === 'nostr-public') return 'Public Nostr · Reads and writes';
  if (mode === 'nostr-private') return 'Private Nostr · Reads and writes';
  return mode === 'read' ? 'Read only' : 'Allow writes';
}
export function relayNotice(privateRoute) {
  return html`${privateRoute
    ? 'Only clients that send X-Sol-Access in the WebSocket handshake can connect. Standard browser WebSockets cannot set this header.'
    : 'Anyone with the address can request reads and writes. Use a native client or a same-origin browser client.'}
    Use the exact path without redirects. The relay controls NIP-42 authentication and content. Sol does not sign or announce events.`;
}
export function relayInfo(privateRoute) {
  return html`<span class="row-sub wraps">${relayNotice(privateRoute)}</span>
    <span class="row-sub wraps">UTF-8 JSON arrays up to 256 KiB. Connections close after 2 minutes idle or 15 minutes total.</span>`;
}

// Never submit a raw credential, write it to storage or render it in the form.
const hex = bytes => Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
export async function copyNewToken(write) {
  if (!crypto.subtle) throw new Error('Secure browser required');
  const token = hex(crypto.getRandomValues(new Uint8Array(32)));
  const digest = crypto.subtle.digest('SHA-256', new TextEncoder().encode(token));
  await write(token);
  return 'sha256:' + hex(new Uint8Array(await digest));
}
