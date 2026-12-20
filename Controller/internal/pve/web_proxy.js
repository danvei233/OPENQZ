(() => {
  const base = new URL(document.baseURI);
  function mapped(value) {
    const url = new URL(value, base);
    if (url.origin !== base.origin) return url.href;
    if (!url.pathname.startsWith(base.pathname)) {
      url.pathname = base.pathname + url.pathname.slice(1);
    }
    return url.href;
  }

  // The sandbox has an opaque origin. Keep ExtJS preferences and the PVE
  // login ticket in this document only, never in the master's cookie jar.
  for (const key of ['localStorage', 'sessionStorage']) {
    const values = Object.create(null);
    const storage = {
      get length() { return Object.keys(values).length; },
      key: index => Object.keys(values)[index] ?? null,
      getItem: name => values[name] ?? null,
      setItem: (name, value) => { values[name] = String(value); },
      removeItem: name => { delete values[name]; },
      clear: () => Object.keys(values).forEach(name => delete values[name]),
    };
    Object.defineProperty(window, key, {value: new Proxy(storage, {
      get: (target, name) => name in target ? target[name] : values[name],
      set: (_, name, value) => { storage.setItem(name, value); return true; },
      deleteProperty: (_, name) => { storage.removeItem(name); return true; },
    })});
  }
  const cookies = new Map();
  Object.defineProperty(document, 'cookie', {
    get: () => [...cookies].map(([key, value]) => key + '=' + value).join('; '),
    set(text) {
      const [pair, ...attrs] = String(text).split(';');
      const i = pair.indexOf('=');
      if (i < 1) return;
      const key = pair.slice(0, i).trim();
      const expired = attrs.some(a => /^\s*max-age=0$/i.test(a) ||
        (/^\s*expires=/i.test(a) && Date.parse(a.slice(a.indexOf('=') + 1)) <= Date.now()));
      if (expired || !pair.slice(i + 1)) cookies.delete(key);
      else cookies.set(key, pair.slice(i + 1));
    },
  });
  const header = 'X-OpenQZ-PVE-Ticket';
  const ticket = url => url.startsWith(base.href + 'api2/') && cookies.get('PVEAuthCookie');
  const open = XMLHttpRequest.prototype.open;
  XMLHttpRequest.prototype.open = function(method, input, ...args) {
    const url = mapped(input);
    open.call(this, method, url, ...args);
    const value = ticket(url);
    if (value) this.setRequestHeader(header, value);
  };
  const fetch = window.fetch.bind(window);
  window.fetch = (input, options) => {
    const request = input instanceof Request ? input : null;
    const url = mapped(request ? request.url : input);
    const headers = new Headers(options?.headers ?? request?.headers);
    const value = ticket(url);
    if (value) headers.set(header, value);
    return fetch(request ? new Request(url, request) : url, {...options, headers, credentials: 'omit'});
  };
  for (const [type, key] of [[HTMLScriptElement, 'src'], [HTMLLinkElement, 'href'], [HTMLImageElement, 'src'], [HTMLFormElement, 'action']]) {
    const d = Object.getOwnPropertyDescriptor(type.prototype, key);
    Object.defineProperty(type.prototype, key, {...d, set(value) { d.set.call(this, mapped(value)); }});
  }
  const set = Element.prototype.setAttribute;
  Element.prototype.setAttribute = function(key, value) {
    return set.call(this, key, ['src', 'href', 'action'].includes(key) && String(value).startsWith('/') ? mapped(value) : value);
  };
})();
