'use strict';

/**
 * [Sozvon fork] The signalling transport the client talks over.
 *
 * A websocket upgrade is refused by the hosting gateway when it carries an
 * Origin or User-Agent header, which a browser always sends, so on such a
 * deployment the same protocol runs over two ordinary requests instead: an
 * event stream the server pushes down, and POSTs this side sends up.  Both
 * transports expose the same small interface, so the session code above
 * this file does not know which one it has.
 *
 * The interface is: readyState, send(string), close(), and the onopen,
 * onmessage, onerror and onclose handlers.
 */

/** How long to wait before retrying a POST that failed on the network. */
const SEND_RETRY_DELAY = 250;
/** How many frames to hold while a POST is in flight. */
const SEND_QUEUE_LIMIT = 256;

/**
 * A random token identifying one stream.  The GET and the POSTs must agree
 * on it, and it must not be guessable: another client could otherwise post
 * into someone else's session.
 */
function makeStreamToken() {
    const bytes = new Uint8Array(24);
    if(typeof crypto !== 'undefined' && crypto.getRandomValues) {
        crypto.getRandomValues(bytes);
    } else {
        for(let i = 0; i < bytes.length; i++)
            bytes[i] = Math.floor(Math.random() * 256);
    }
    return Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
}

/**
 * @constructor
 * @param {string} url  the signalling endpoint (ws:// or wss://)
 */
function SSETransport(url) {
    this.url = url;
    this.readyState = 0;
    this.token = makeStreamToken();
    this.onopen = null;
    this.onmessage = null;
    this.onerror = null;
    this.onclose = null;

    this._source = null;
    this._queue = [];
    this._sending = false;
    this._closed = false;

    // The stream lives beside the page, not at whatever host the server put
    // in its endpoint: behind a reverse proxy that field can carry the
    // proxy's internal address (127.0.0.1), which the browser cannot reach.
    // The page's own origin is the one address that is certainly correct.
    this._streamUrl = '/sse/stream?token=' + this.token;
    this._sendUrl = '/sse/send?token=' + this.token;

    // The session code reads the ready-state constants off the socket object
    // itself (`socket.readyState === socket.OPEN`), as it does with a real
    // WebSocket.  Without them the comparison is against undefined and every
    // send is refused with "Connection is not open".
    this.CONNECTING = 0;
    this.OPEN = 1;
    this.CLOSING = 2;
    this.CLOSED = 3;

    this._open();
}

// The session code reads the ready-state constants off the socket object, the
// way it does with a real WebSocket.  Without these, "is this open?" compares
// against undefined and every send is refused.
SSETransport.CONNECTING = 0;
SSETransport.OPEN = 1;
SSETransport.CLOSING = 2;
SSETransport.CLOSED = 3;

SSETransport.prototype._open = function() {
    const self = this;
    let source;
    try {
        source = new EventSource(this._streamUrl);
    } catch(e) {
        this._fail(e);
        return;
    }
    this._source = source;

    source.onopen = function() {
        if(self._closed)
            return;
        self.readyState = 1;
        if(self.onopen)
            self.onopen.call(self, { type: 'open' });
        self._flush();
    };

    source.onmessage = function(e) {
        if(self._closed)
            return;
        let payload;
        try {
            payload = JSON.parse(e.data);
        } catch(err) {
            console.warn('malformed event', e.data);
            return;
        }
        // A frame carries its own type so a binary frame stays distinguishable
        // from a text one, matching what the websocket delivered.
        let data = payload.d;
        if(payload.t === 2) {
            const bytes = Uint8Array.from(atob(data), c => c.charCodeAt(0));
            data = new Blob([bytes]);
        }
        if(self.onmessage)
            self.onmessage.call(self, { type: 'message', data });
    };

    source.onerror = function() {
        if(self._closed)
            return;
        // EventSource reconnects on its own after a transport error; only a
        // closed stream is final.  Report it either way so the session can
        // decide, and let the browser's retry bring the stream back.
        if(source.readyState === 2) {
            self._fail(new Error('event stream closed'));
        } else if(self.onerror) {
            self.onerror.call(self, { type: 'error' });
        }
    };
};

SSETransport.prototype.send = function(data) {
    if(this._closed)
        return;
    if(this._queue.length >= SEND_QUEUE_LIMIT) {
        console.warn('send queue full, dropping frame');
        return;
    }
    this._queue.push(data);
    this._flush();
};

SSETransport.prototype._flush = function() {
    if(this._sending || this._closed)
        return;
    const next = this._queue.shift();
    if(next === undefined)
        return;

    const self = this;
    this._sending = true;
    fetch(this._sendUrl, {
        method: 'POST',
        headers: { 'Content-Type': 'text/plain;charset=UTF-8' },
        body: next,
        // The session cookie is what the server uses to authorise the POST.
        credentials: 'same-origin',
        keepalive: true,
    }).then(function(res) {
        self._sending = false;
        if(res.status === 404 || res.status === 410) {
            // The stream is gone: the GET side will report the close.
            return;
        }
        self._flush();
    }).catch(function() {
        // A network hiccup: put the frame back and try again shortly.
        self._sending = false;
        self._queue.unshift(next);
        setTimeout(function() { self._flush(); }, SEND_RETRY_DELAY);
    });
};

SSETransport.prototype.close = function() {
    if(this._closed)
        return;
    this._closed = true;
    this.readyState = 3;
    if(this._source) {
        try { this._source.close(); } catch(e) { /* already gone */ }
        this._source = null;
    }
    if(this.onclose)
        this.onclose.call(this, { type: 'close', code: 1000, reason: '', wasClean: true });
};

SSETransport.prototype._fail = function(err) {
    if(this._closed)
        return;
    this._closed = true;
    this.readyState = 3;
    if(this._source) {
        try { this._source.close(); } catch(e) { /* already gone */ }
        this._source = null;
    }
    if(this.onerror)
        this.onerror.call(this, { type: 'error', error: err });
    if(this.onclose)
        this.onclose.call(this, { type: 'close', code: 1006, reason: String(err), wasClean: false });
};

/**
 * Build the transport a session should use.
 *
 * A `transport` of "sse" forces the HTTP path; anything else keeps the
 * browser's WebSocket.  The server advertises which one it expects in the
 * group status, because only it knows what its gateway allows.
 *
 * @param {string} url
 * @param {string} [transport]
 * @returns {WebSocket|SSETransport}
 */
function openSocket(url, transport) {
    if(transport === 'sse') {
        try {
            return new SSETransport(url);
        } catch(e) {
            console.warn('sse transport unavailable, falling back to websocket', e);
        }
    }
    return new WebSocket(url);
}
