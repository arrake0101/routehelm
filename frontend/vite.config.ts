import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import type { IncomingMessage, ServerResponse } from 'node:http';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';
import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import wails from '@wailsio/runtime/plugins/vite';
import { buildDeduplicatedLocaleModules } from './src/lib/locale-dedupe';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const bindingsDir = path.resolve(__dirname, 'bindings');
const useWailsPlugin =
  process.env.ROUTEHELM_DISABLE_WAILS_PLUGIN !== '1' &&
  fs.existsSync(path.join(bindingsDir, 'routehelm'));

/**
 * Rewrites `import { IconA, IconB as B } from 'lucide-react'` directly to
 * `'lucide-react/dist/esm/icons/<file>.mjs'` during production builds so
 * Rollup/Vite skips opening & parsing unused icon modules from
 * lucide-react's barrel file.
 */
function lucideDirectImportsPlugin(): Plugin {
  let iconMap: Map<string, string> | null = null;
  function getIconMap(): Map<string, string> {
    if (iconMap) return iconMap;
    iconMap = new Map<string, string>();
    const barrelPath = path.resolve(
      __dirname,
      'node_modules/lucide-react/dist/esm/lucide-react.mjs',
    );
    if (!fs.existsSync(barrelPath)) return iconMap;
    const text = fs.readFileSync(barrelPath, 'utf8');
    const lineRe = /^export\s*\{([^}]+)\}\s*from\s*'\.\/icons\/([^']+\.mjs)';/gm;
    let m: RegExpExecArray | null;
    while ((m = lineRe.exec(text)) !== null) {
      const target = `lucide-react/dist/esm/icons/${m[2]}`;
      for (const spec of m[1].split(',')) {
        const asMatch = /default\s+as\s+([A-Za-z0-9_$]+)/.exec(spec);
        if (asMatch) {
          iconMap.set(asMatch[1], target);
        }
      }
    }
    return iconMap;
  }

  return {
    name: 'routehelm-lucide-direct-imports',
    apply: 'build',
    transform(code, id) {
      const norm = id.replace(/\\/g, '/');
      if (norm.includes('/node_modules/') || !code.includes('lucide-react')) {
        return null;
      }
      const map = getIconMap();
      if (map.size === 0) return null;
      const importRe = /import\s*\{([^}]+)\}\s*from\s*['"]lucide-react['"]\s*;?/g;
      let changed = false;
      const next = code.replace(importRe, (full, specsRaw: string) => {
        const mappedLines: string[] = [];
        const fallbackSpecs: string[] = [];
        for (const part of specsRaw.split(',')) {
          const trimmed = part.trim();
          if (!trimmed) continue;
          const m = /^([A-Za-z0-9_$]+)(?:\s+as\s+([A-Za-z0-9_$]+))?$/.exec(trimmed);
          if (!m) return full;
          const imported = m[1];
          const local = m[2] || imported;
          const target = map.get(imported);
          if (target) {
            mappedLines.push(`import ${local} from '${target}';`);
          } else {
            fallbackSpecs.push(trimmed);
          }
        }
        if (mappedLines.length === 0) return full;
        changed = true;
        if (fallbackSpecs.length > 0) {
          mappedLines.push(`import { ${fallbackSpecs.join(', ')} } from 'lucide-react';`);
        }
        return mappedLines.join('\n');
      });
      return changed ? { code: next, map: null } : null;
    },
  };
}

const vitePort = Number(process.env.WAILS_VITE_PORT) || 9245;

const CFSM_PREVIEW_THEME_ALIASES: Record<string, string> = {
  routehelm: 'official-default',
  lumina: 'luminaplus',
  atlas: 'emerald',
};

const CFSM_SAFE_THEME_ID_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;

function cfsmContentTypeForPath(relPath: string): string {
  const clean = relPath.split('?')[0].toLowerCase();
  const ext = path.posix.extname(clean);
  switch (ext) {
    case '.html':
    case '.htm':
      return 'text/html; charset=utf-8';
    case '.js':
    case '.mjs':
      return 'application/javascript; charset=utf-8';
    case '.css':
      return 'text/css; charset=utf-8';
    case '.json':
    case '.map':
    case '.webmanifest':
      return 'application/json; charset=utf-8';
    case '.svg':
      return 'image/svg+xml';
    case '.png':
      return 'image/png';
    case '.jpg':
    case '.jpeg':
      return 'image/jpeg';
    case '.webp':
      return 'image/webp';
    case '.gif':
      return 'image/gif';
    case '.ico':
      return 'image/x-icon';
    case '.avif':
      return 'image/avif';
    case '.woff':
      return 'font/woff';
    case '.woff2':
      return 'font/woff2';
    case '.ttf':
      return 'font/ttf';
    case '.otf':
      return 'font/otf';
    case '.ogg':
      return 'audio/ogg';
    case '.mp3':
      return 'audio/mpeg';
    case '.wav':
      return 'audio/wav';
    case '.wasm':
      return 'application/wasm';
    case '.txt':
      return 'text/plain; charset=utf-8';
    default:
      return 'application/octet-stream';
  }
}

function sanitizeCfsmRelPath(relPath: string): string | null {
  if (relPath.includes('\\') || relPath.includes('\0')) return null;
  const trimmed = relPath.replace(/^\/+/, '');
  if (!trimmed || trimmed === '.') return '';
  for (const seg of trimmed.split('/')) {
    if (seg === '..') return null;
  }
  const clean = path.posix.normalize(trimmed);
  if (clean === '.' || clean === '..' || clean.startsWith('../')) return null;
  return clean;
}

function unpackCfsmRhpk(bundlePath: string): Map<string, Buffer> {
  const files = new Map<string, Buffer>();
  if (!fs.existsSync(bundlePath)) return files;
  const rawBuf = fs.readFileSync(bundlePath);

  // Format 1: indexed RHP2 (content-addressed dedup + per-theme LZMA1/RAW/GZIP chunks).
  if (rawBuf.length >= 12 && rawBuf.subarray(0, 4).toString('ascii') === 'RHP2') {
    const chunkCount = rawBuf.readUInt32BE(4);
    const entryCount = rawBuf.readUInt32BE(8);
    let pos = 12;
    if (pos + chunkCount * 13 > rawBuf.length) return files;

    const chunks: Array<{ codec: number; dataOffset: number; compLen: number; rawLen: number }> = [];
    for (let i = 0; i < chunkCount; i++) {
      chunks.push({
        codec: rawBuf.readUInt8(pos),
        dataOffset: rawBuf.readUInt32BE(pos + 1),
        compLen: rawBuf.readUInt32BE(pos + 5),
        rawLen: rawBuf.readUInt32BE(pos + 9),
      });
      pos += 13;
    }

    const rawEntries: Array<{ name: string; chunkIdx: number; blobOffset: number; blobLen: number }> = [];
    for (let i = 0; i < entryCount; i++) {
      if (pos + 2 > rawBuf.length) return files;
      const pathLen = rawBuf.readUInt16BE(pos);
      pos += 2;
      if (pos + pathLen + 12 > rawBuf.length) return files;
      const name = rawBuf.subarray(pos, pos + pathLen).toString('utf8');
      pos += pathLen;
      const chunkIdx = rawBuf.readUInt32BE(pos);
      const blobOffset = rawBuf.readUInt32BE(pos + 4);
      const blobLen = rawBuf.readUInt32BE(pos + 8);
      pos += 12;
      rawEntries.push({ name, chunkIdx, blobOffset, blobLen });
    }

    const decodedChunks: Array<Buffer | null> = new Array(chunkCount).fill(null);
    const lzmaIndices: number[] = [];
    for (let i = 0; i < chunkCount; i++) {
      const ch = chunks[i];
      if (ch.dataOffset + ch.compLen > rawBuf.length) return files;
      const slice = rawBuf.subarray(ch.dataOffset, ch.dataOffset + ch.compLen);
      if (ch.codec === 0) {
        decodedChunks[i] = slice;
      } else if (ch.codec === 2) {
        decodedChunks[i] = zlib.gunzipSync(slice);
      } else if (ch.codec === 1) {
        lzmaIndices.push(i);
      }
    }

    if (lzmaIndices.length > 0) {
      const maxBuffer = 64 * 1024 * 1024;
      const reqParts: Buffer[] = [Buffer.allocUnsafe(4)];
      reqParts[0].writeUInt32BE(lzmaIndices.length, 0);
      for (const idx of lzmaIndices) {
        const ch = chunks[idx];
        const slice = rawBuf.subarray(ch.dataOffset, ch.dataOffset + ch.compLen);
        const lenBuf = Buffer.allocUnsafe(4);
        lenBuf.writeUInt32BE(slice.length, 0);
        reqParts.push(lenBuf, slice);
      }
      const reqPayload = Buffer.concat(reqParts);
      const pyCode = [
        'import lzma, struct, sys',
        'data = sys.stdin.buffer.read()',
        'pos = 0',
        'count = struct.unpack_from(">I", data, pos)[0]; pos += 4',
        'out = [struct.pack(">I", count)]',
        'for _ in range(count):',
        '    n = struct.unpack_from(">I", data, pos)[0]; pos += 4',
        '    dec = lzma.decompress(data[pos:pos+n], format=lzma.FORMAT_ALONE); pos += n',
        '    out.append(struct.pack(">I", len(dec)))',
        '    out.append(dec)',
        'sys.stdout.buffer.write(b"".join(out))',
      ].join('\n');

      let batchDecoded = false;
      for (const py of ['python3', 'python']) {
        const res = spawnSync(py, ['-c', pyCode], { input: reqPayload, maxBuffer });
        if (res.status === 0 && Buffer.isBuffer(res.stdout) && res.stdout.length >= 4) {
          const outBuf = res.stdout;
          let oPos = 0;
          const cnt = outBuf.readUInt32BE(oPos);
          oPos += 4;
          if (cnt === lzmaIndices.length) {
            let ok = true;
            for (let k = 0; k < cnt; k++) {
              if (oPos + 4 > outBuf.length) {
                ok = false;
                break;
              }
              const n = outBuf.readUInt32BE(oPos);
              oPos += 4;
              if (oPos + n > outBuf.length) {
                ok = false;
                break;
              }
              decodedChunks[lzmaIndices[k]] = outBuf.subarray(oPos, oPos + n);
              oPos += n;
            }
            if (ok && oPos === outBuf.length) {
              batchDecoded = true;
              break;
            }
          }
        }
      }

      if (!batchDecoded) {
        const xzBins =
          process.platform === 'win32'
            ? ['xz', 'C:\\Program Files\\Git\\usr\\bin\\xz.exe']
            : ['xz'];
        for (const idx of lzmaIndices) {
          const ch = chunks[idx];
          const slice = rawBuf.subarray(ch.dataOffset, ch.dataOffset + ch.compLen);
          for (const bin of xzBins) {
            const res = spawnSync(bin, ['--format=lzma', '-dc'], { input: slice, maxBuffer });
            if (res.status === 0 && Buffer.isBuffer(res.stdout)) {
              decodedChunks[idx] = res.stdout;
              break;
            }
          }
        }
      }
    }

    for (const e of rawEntries) {
      const chBuf = decodedChunks[e.chunkIdx];
      if (!chBuf || e.blobOffset + e.blobLen > chBuf.length) continue;
      const clean = sanitizeCfsmRelPath(e.name);
      if (clean) {
        files.set(clean, chBuf.subarray(e.blobOffset, e.blobOffset + e.blobLen));
      }
    }
    return files;
  }

  // Format 2: legacy gzip RHPK fallback.
  if (rawBuf.length < 2 || rawBuf[0] !== 0x1f || rawBuf[1] !== 0x8b) {
    return files;
  }
  const data = zlib.gunzipSync(rawBuf);
  if (data.length < 4 || data.subarray(0, 4).toString('ascii') !== 'RHPK') {
    return files;
  }
  let pos = 4;
  while (pos < data.length) {
    if (pos + 4 > data.length) break;
    const nameLen = data.readUInt32BE(pos);
    pos += 4;
    if (pos + nameLen + 4 > data.length) break;
    const name = data.subarray(pos, pos + nameLen).toString('utf8');
    pos += nameLen;
    const bodyLen = data.readUInt32BE(pos);
    pos += 4;
    if (pos + bodyLen > data.length) break;
    const body = data.subarray(pos, pos + bodyLen);
    pos += bodyLen;
    const clean = sanitizeCfsmRelPath(name);
    if (clean) {
      files.set(clean, body);
    }
  }
  return files;
}

export function buildCfsmStandaloneShim(themeId: string): string {
  const safeThemeId = JSON.stringify(themeId);
  return `<script data-rh-cfsm-shim="standalone">(function(){
var THEME_ID=${safeThemeId};
var ORIGIN=window.location.origin;
var PREVIEW_PREFIX_RE=/^\\/__cfsm_preview\\/[^/]+/;
var rpcSeq=1;
var wsSeq=1;
var pendingRpc=new Map();
var sockets=new Map();
function normalizePath(p){
  var stripped=p.replace(PREVIEW_PREFIX_RE,'');
  return stripped||'/';
}
function postToParent(payload){
  if(window.parent&&window.parent!==window){
    window.parent.postMessage(payload,ORIGIN);
  }
}
window.addEventListener('message',function(ev){
  if(ev.source!==window.parent||ev.origin!==ORIGIN)return;
  var d=ev&&ev.data;
  if(!d||typeof d!=='object')return;
  if(d.type==='rh-cfsm-rpc-response'&&typeof d.id==='string'){
    var entry=pendingRpc.get(d.id);
    if(entry){
      pendingRpc.delete(d.id);
      clearTimeout(entry.timer);
      var rawBody=typeof d.body==='string'?d.body:JSON.stringify(d.body===undefined?null:d.body);
      var hdrs=Object.assign({'Content-Type':'application/json; charset=utf-8'},d.headers||{});
      entry.resolve(new Response(rawBody,{status:typeof d.status==='number'?d.status:200,headers:hdrs}));
    }
    return;
  }
  if(d.type==='rh-cfsm-ws-event'&&typeof d.wsId==='string'){
    var sock=sockets.get(d.wsId);
    if(sock)sock._handleParentEvent(d);
  }
});
var origFetch=window.fetch.bind(window);
window.fetch=function(input,init){
  try{
    var rawUrl=typeof input==='string'?input:(input instanceof URL?input.href:(input&&typeof input.url==='string'?input.url:''));
    var parsed=new URL(rawUrl,window.location.href);
    var normPath=normalizePath(parsed.pathname);
    if(parsed.origin===ORIGIN&&(normPath==='/theme'||normPath.indexOf('/api/')===0)){
      var method=(init&&init.method)||(input&&typeof input==='object'&&'method' in input&&input.method)||'GET';
      var upperMethod=String(method).toUpperCase();
      var reqPath=normPath+(parsed.search||'');
      var sendRpc=function(bodyStr){
        return new Promise(function(resolve,reject){
          if(init&&init.signal&&init.signal.aborted){
            reject(new DOMException('The operation was aborted.','AbortError'));
            return;
          }
          var id='rpc_'+(rpcSeq++);
          var timer=setTimeout(function(){
            pendingRpc.delete(id);
            reject(new Error('CFSM standalone RPC timeout: '+reqPath));
          },15000);
          pendingRpc.set(id,{resolve:resolve,reject:reject,timer:timer});
          if(init&&init.signal){
            init.signal.addEventListener('abort',function(){
              if(pendingRpc.has(id)){
                pendingRpc.delete(id);
                clearTimeout(timer);
                reject(new DOMException('The operation was aborted.','AbortError'));
              }
            },{once:true});
          }
          postToParent({type:'rh-cfsm-rpc',id:id,method:upperMethod,path:reqPath,body:bodyStr,themeId:THEME_ID});
        });
      };
      if(init&&init.body!==undefined&&init.body!==null){
        return sendRpc(typeof init.body==='string'?init.body:String(init.body));
      }
      if(input instanceof Request&&upperMethod!=='GET'&&upperMethod!=='HEAD'){
        return input.clone().text().then(sendRpc,function(){return sendRpc(undefined);});
      }
      return sendRpc(undefined);
    }
  }catch(_e){}
  return origFetch(input,init);
};
var OrigWS=window.WebSocket;
function VirtualWebSocket(url,protocols){
  var parsed=new URL(String(url),window.location.href);
  var normPath=normalizePath(parsed.pathname);
  var sameHost=parsed.host===window.location.host;
  if(!sameHost||normPath.indexOf('/api/ws')!==0){
    return protocols!==undefined?new OrigWS(url,protocols):new OrigWS(url);
  }
  this._wsId='ws_'+(wsSeq++);
  this.url=parsed.href;
  this.protocol=typeof protocols==='string'?protocols:(Array.isArray(protocols)&&protocols[0]?protocols[0]:'');
  this.extensions='';
  this.bufferedAmount=0;
  this.binaryType='blob';
  this.readyState=0;
  this.onopen=null;
  this.onmessage=null;
  this.onerror=null;
  this.onclose=null;
  this._listeners={open:[],message:[],error:[],close:[]};
  sockets.set(this._wsId,this);
  postToParent({type:'rh-cfsm-ws-open',wsId:this._wsId,url:normPath+(parsed.search||''),themeId:THEME_ID});
}
VirtualWebSocket.CONNECTING=0;
VirtualWebSocket.OPEN=1;
VirtualWebSocket.CLOSING=2;
VirtualWebSocket.CLOSED=3;
VirtualWebSocket.prototype.CONNECTING=0;
VirtualWebSocket.prototype.OPEN=1;
VirtualWebSocket.prototype.CLOSING=2;
VirtualWebSocket.prototype.CLOSED=3;
VirtualWebSocket.prototype.addEventListener=function(type,fn){
  if(!this._listeners[type])this._listeners[type]=[];
  if(typeof fn==='function'&&this._listeners[type].indexOf(fn)===-1)this._listeners[type].push(fn);
};
VirtualWebSocket.prototype.removeEventListener=function(type,fn){
  var arr=this._listeners[type];
  if(!arr)return;
  var idx=arr.indexOf(fn);
  if(idx>=0)arr.splice(idx,1);
};
VirtualWebSocket.prototype.dispatchEvent=function(ev){
  var arr=this._listeners[ev.type]||[];
  var handler=this['on'+ev.type];
  if(typeof handler==='function'){try{handler.call(this,ev);}catch(_e){}}
  for(var i=0;i<arr.length;i++){try{arr[i].call(this,ev);}catch(_e){}}
  return true;
};
VirtualWebSocket.prototype.send=function(data){
  if(this.readyState!==1)return;
  postToParent({type:'rh-cfsm-ws-send',wsId:this._wsId,data:typeof data==='string'?data:String(data)});
};
VirtualWebSocket.prototype.close=function(code,reason){
  if(this.readyState===3)return;
  this.readyState=3;
  sockets.delete(this._wsId);
  postToParent({type:'rh-cfsm-ws-close',wsId:this._wsId,code:code||1000,reason:reason||''});
  var ev=typeof CloseEvent==='function'?new CloseEvent('close',{code:code||1000,reason:reason||'',wasClean:true}):new Event('close');
  this.dispatchEvent(ev);
};
VirtualWebSocket.prototype._handleParentEvent=function(msg){
  if(msg.event==='open'){
    if(this.readyState!==0)return;
    this.readyState=1;
    this.dispatchEvent(new Event('open'));
  }else if(msg.event==='message'){
    if(this.readyState!==1)return;
    var payload=typeof msg.data==='string'?msg.data:JSON.stringify(msg.data);
    this.dispatchEvent(new MessageEvent('message',{data:payload}));
  }else if(msg.event==='error'){
    this.dispatchEvent(new Event('error'));
  }else if(msg.event==='close'){
    if(this.readyState===3)return;
    this.readyState=3;
    sockets.delete(this._wsId);
    var ev=typeof CloseEvent==='function'?new CloseEvent('close',{code:msg.code||1000,reason:msg.reason||'',wasClean:true}):new Event('close');
    this.dispatchEvent(ev);
  }
};
window.WebSocket=VirtualWebSocket;
function isAdminTarget(href){
  if(!href)return false;
  var clean=String(href).trim();
  if(/^#?\\/?admin(\\/|\\?|#|$)/i.test(clean))return true;
  try{
    var u=new URL(clean,window.location.href);
    var np=normalizePath(u.pathname);
    if(/^\\/admin(\\/|$)/i.test(np))return true;
    if(/^#\\/?admin(\\/|\\?|$)/i.test(u.hash||''))return true;
  }catch(_e){}
  return false;
}
document.addEventListener('click',function(e){
  var target=e.target&&e.target.closest?e.target.closest('a[href]'):null;
  if(!target)return;
  var rawHref=target.getAttribute('href')||'';
  if(isAdminTarget(rawHref)||isAdminTarget(target.href)){
    e.preventDefault();
    e.stopPropagation();
    postToParent({type:'rh-cfsm-open-settings'});
    return;
  }
  try{
    var u=new URL(target.href,window.location.href);
    if((u.protocol==='http:'||u.protocol==='https:')&&(u.origin!==ORIGIN||target.getAttribute('target')==='_blank')){
      e.preventDefault();
      e.stopPropagation();
      postToParent({type:'rh-cfsm-open-external',url:u.href});
    }
  }catch(_e){}
},true);
window.addEventListener('hashchange',function(){
  if(/^#\\/?admin(\\/|\\?|$)/i.test(window.location.hash||'')){
    try{window.history.replaceState(null,'','#/');}catch(_e){window.location.hash='#/';}
    postToParent({type:'rh-cfsm-open-settings'});
  }
});
var origOpen=window.open;
window.open=function(url){
  try{
    var u=new URL(String(url||''),window.location.href);
    if(isAdminTarget(u.href)){
      postToParent({type:'rh-cfsm-open-settings'});
      return null;
    }
    if(u.protocol==='http:'||u.protocol==='https:'){
      postToParent({type:'rh-cfsm-open-external',url:u.href});
      return null;
    }
  }catch(_e){}
  return origOpen?origOpen.apply(window,arguments):null;
};
window.addEventListener('pagehide',function(){
  sockets.forEach(function(s){
    postToParent({type:'rh-cfsm-ws-close',wsId:s._wsId,code:1001,reason:'pagehide'});
  });
  sockets.clear();
});
})();</script>`;
}

export function transformCfsmPreviewHtml(rawHtml: string, themeId: string): string {
  const prefix = `/__cfsm_preview/${themeId}`;
  let html = rawHtml
    .replace(/<meta[^>]*http-equiv=["']?Content-Security-Policy["']?[^>]*>/gi, '')
    .replace(/<meta[^>]*name=["']?referrer["']?[^>]*>/gi, '')
    .replace(/(src|href)=(["'])\.?\/?assets\//gi, `$1=$2${prefix}/assets/`)
    .replace(/(src|href)=(["'])\.?\/?static\//gi, `$1=$2${prefix}/static/`)
    .replace(/(src|href)=(["'])\.?\/?(flags|os-icons|files|mikus)\//gi, `$1=$2${prefix}/$3/`)
    .replace(
      /(src|href)=(["'])\/?(favicon\.ico|favicon\.png|manifest\.json)(["'])/gi,
      `$1=$2${prefix}/$3$4`,
    );

  const injection = `<meta name="apiBase" content="">\n${buildCfsmStandaloneShim(themeId)}`;
  if (/<head[^>]*>/i.test(html)) {
    html = html.replace(/<head[^>]*>/i, (match) => `${match}\n${injection}`);
  } else {
    html = `${injection}\n${html}`;
  }
  return html;
}

function cfsmPreviewPlugin(): Plugin {
  const bundlePath = path.resolve(__dirname, '../internal/probe/cfsmassets/cfsm_bundle.rhpack.gz');
  let bundleCache: Map<string, Buffer> | null = null;
  let sharedLowerIndex: Map<string, string> | null = null;
  let lastPreviewThemeId = 'official-default';

  const getBundle = (): Map<string, Buffer> => {
    if (!bundleCache) {
      bundleCache = unpackCfsmRhpk(bundlePath);
      sharedLowerIndex = new Map<string, string>();
      for (const key of bundleCache.keys()) {
        if (key.startsWith('shared/')) {
          sharedLowerIndex.set(key.toLowerCase(), key);
        }
      }
    }
    return bundleCache;
  };

  const resolveThemeId = (rawId: string): string => {
    const lower = rawId.trim().toLowerCase();
    const mapped = CFSM_PREVIEW_THEME_ALIASES[lower] ?? lower;
    if (!CFSM_SAFE_THEME_ID_RE.test(mapped)) return 'official-default';
    return mapped;
  };

  const lookupSharedCaseInsensitive = (
    files: Map<string, Buffer>,
    relPath: string,
  ): Buffer | undefined => {
    const direct = files.get(`shared/${relPath}`);
    if (direct) return direct;
    const mappedKey = sharedLowerIndex?.get(`shared/${relPath.toLowerCase()}`);
    return mappedKey ? files.get(mappedKey) : undefined;
  };

  const lookupAsset = (
    files: Map<string, Buffer>,
    themeId: string | null,
    relPath: string,
  ): Buffer | undefined => {
    const clean = sanitizeCfsmRelPath(relPath);
    if (!clean) return undefined;
    if (themeId) {
      const themeHit = files.get(`themes/${themeId}/${clean}`);
      if (themeHit) return themeHit;
    }
    const sharedHit = lookupSharedCaseInsensitive(files, clean);
    if (sharedHit) return sharedHit;

    const lower = clean.toLowerCase();
    if (lower.startsWith('os-icons/')) {
      const base = clean.slice('os-icons/'.length);
      if (!base.toLowerCase().startsWith('os-')) {
        const prefixed = lookupSharedCaseInsensitive(files, `os-icons/os-${base}`);
        if (prefixed) return prefixed;
      }
      if (lower.endsWith('.svg')) {
        return files.get('shared/os-icons/os-unknown.svg');
      }
    }

    if (lower.startsWith('flags/')) {
      if (lower === 'flags/tw.svg') {
        return files.get('shared/flags/cn.svg');
      }
      if (lower.endsWith('.svg')) {
        return files.get('shared/flags/xx.svg');
      }
    }
    return undefined;
  };

  const sendBuffer = (
    res: ServerResponse,
    buf: Buffer,
    contentType: string,
    cacheControl: string,
    isHead: boolean,
  ) => {
    res.statusCode = 200;
    res.setHeader('Content-Type', contentType);
    res.setHeader('Content-Length', String(buf.length));
    res.setHeader('Cache-Control', cacheControl);
    if (isHead) {
      res.end();
    } else {
      res.end(buf);
    }
  };

  const hasTraversalSegment = (raw: string, decoded: string): boolean => {
    const rawLower = raw.toLowerCase();
    if (
      rawLower.includes('%2e%2e') ||
      rawLower.includes('%5c') ||
      rawLower.includes('%00') ||
      decoded.includes('\\') ||
      decoded.includes('\0')
    ) {
      return true;
    }
    return decoded.split('/').includes('..');
  };

  const handleRequest = (
    req: IncomingMessage,
    res: ServerResponse,
    next: () => void,
  ): void => {
    if (!req.url || (req.method !== 'GET' && req.method !== 'HEAD')) {
      next();
      return;
    }
    const isHead = req.method === 'HEAD';

    let parsed: URL;
    try {
      parsed = new URL(req.url, 'http://127.0.0.1');
    } catch {
      next();
      return;
    }
    const rawPathname = parsed.pathname;
    let decodedPathname: string;
    try {
      decodedPathname = decodeURIComponent(rawPathname);
    } catch {
      res.statusCode = 400;
      res.end('Bad Request');
      return;
    }

    const isCfsmPath =
      /^\/(__cfsm_preview|static|flags|os-icons|files|mikus|assets)(\/|$)/i.test(rawPathname) ||
      /^\/(__cfsm_preview|static|flags|os-icons|files|mikus|assets)(\/|$)/i.test(decodedPathname);
    if (isCfsmPath && hasTraversalSegment(rawPathname, decodedPathname)) {
      res.statusCode = 400;
      res.end('Invalid path');
      return;
    }

    const previewNoSlash = /^\/__cfsm_preview\/([a-z0-9][a-z0-9_-]{0,63})$/i.exec(decodedPathname);
    if (previewNoSlash) {
      res.statusCode = 302;
      res.setHeader('Location', `/__cfsm_preview/${previewNoSlash[1]}/${parsed.search}`);
      res.end();
      return;
    }

    const previewMatch = /^\/__cfsm_preview\/([a-z0-9][a-z0-9_-]{0,63})\/(.*)$/i.exec(
      decodedPathname,
    );
    if (previewMatch) {
      const files = getBundle();
      if (files.size === 0) {
        res.statusCode = 503;
        res.end('CFSM preview bundle unavailable');
        return;
      }
      const requestedId = resolveThemeId(previewMatch[1]);
      const rest = previewMatch[2] || '';
      const resolvedId = files.has(`themes/${requestedId}/index.html`)
        ? requestedId
        : 'official-default';

      if (rest === '' || rest === 'index.html') {
        lastPreviewThemeId = resolvedId;
        const htmlBuf = files.get(`themes/${resolvedId}/index.html`);
        if (!htmlBuf) {
          res.statusCode = 404;
          res.end('Theme entry not found');
          return;
        }
        const transformed = transformCfsmPreviewHtml(htmlBuf.toString('utf8'), resolvedId);
        sendBuffer(
          res,
          Buffer.from(transformed, 'utf8'),
          'text/html; charset=utf-8',
          'no-store',
          isHead,
        );
        return;
      }

      if (rest === 'admin' || rest.startsWith('admin/')) {
        const adminHtml =
          '<!doctype html><html><head><meta charset="utf-8"><script>if(window.parent&&window.parent!==window){window.parent.postMessage({type:"rh-cfsm-open-settings"},window.location.origin);}try{history.back();}catch(_e){}</script></head><body></body></html>';
        sendBuffer(
          res,
          Buffer.from(adminHtml, 'utf8'),
          'text/html; charset=utf-8',
          'no-store',
          isHead,
        );
        return;
      }

      if (sanitizeCfsmRelPath(rest) === null) {
        res.statusCode = 400;
        res.end('Invalid path');
        return;
      }

      const asset = lookupAsset(files, resolvedId, rest);
      if (!asset) {
        res.statusCode = 404;
        res.end('Not found');
        return;
      }
      sendBuffer(res, asset, cfsmContentTypeForPath(rest), 'public, max-age=300', isHead);
      return;
    }

    const referer = typeof req.headers.referer === 'string' ? req.headers.referer : '';
    const refMatch = /\/__cfsm_preview\/([a-z0-9][a-z0-9_-]{0,63})\//i.exec(referer);
    const refThemeId = refMatch ? resolveThemeId(refMatch[1]) : null;

    if (refThemeId && (decodedPathname === '/admin' || decodedPathname.startsWith('/admin/'))) {
      const adminHtml =
        '<!doctype html><html><head><meta charset="utf-8"><script>if(window.parent&&window.parent!==window){window.parent.postMessage({type:"rh-cfsm-open-settings"},window.location.origin);}try{history.back();}catch(_e){}</script></head><body></body></html>';
      sendBuffer(
        res,
        Buffer.from(adminHtml, 'utf8'),
        'text/html; charset=utf-8',
        'no-store',
        isHead,
      );
      return;
    }

    if (/^\/(static|flags|os-icons|files|mikus)\//i.test(decodedPathname)) {
      const files = getBundle();
      const asset = lookupAsset(files, refThemeId || lastPreviewThemeId, decodedPathname);
      if (asset) {
        sendBuffer(
          res,
          asset,
          cfsmContentTypeForPath(decodedPathname),
          'public, max-age=300',
          isHead,
        );
        return;
      }
    }

    if (
      refThemeId &&
      (/^\/assets\//i.test(decodedPathname) ||
        decodedPathname === '/favicon.ico' ||
        decodedPathname === '/favicon.png' ||
        decodedPathname === '/manifest.json')
    ) {
      const files = getBundle();
      const asset = lookupAsset(files, refThemeId, decodedPathname);
      if (asset) {
        sendBuffer(
          res,
          asset,
          cfsmContentTypeForPath(decodedPathname),
          'public, max-age=300',
          isHead,
        );
        return;
      }
    }

    next();
  };

  return {
    name: 'routehelm-cfsm-preview',
    configureServer(server) {
      server.middlewares.use(handleRequest);
    },
    configurePreviewServer(server) {
      server.middlewares.use(handleRequest);
    },
  };
}

function evalLocaleDict(filePath: string): Record<string, string> | null {
  if (!fs.existsSync(filePath)) return null;
  const src = fs.readFileSync(filePath, 'utf8');
  const eqIdx = src.indexOf('=');
  if (eqIdx < 0) return null;
  const body = src.slice(eqIdx + 1).trim();
  const parsed = new Function(`return (${body.replace(/;\s*$/, '')});`)() as unknown;
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;
  return parsed as Record<string, string>;
}

function dedupeLocaleKeysPlugin(): Plugin {
  const zhPath = path.resolve(__dirname, 'src/lib/locales/zh-CN.ts').replace(/\\/g, '/');
  const enPath = path.resolve(__dirname, 'src/lib/locales/en-US.ts').replace(/\\/g, '/');
  let compiled: { zhCode: string; enCode: string } | null | undefined;

  const ensureCompiled = () => {
    if (compiled !== undefined) return compiled;
    const zh = evalLocaleDict(zhPath);
    const en = evalLocaleDict(enPath);
    compiled = zh && en ? buildDeduplicatedLocaleModules(zh, en) : null;
    return compiled;
  };

  return {
    name: 'routehelm-dedupe-locale-keys',
    apply: 'build',
    buildStart() {
      compiled = undefined;
    },
    transform(_code, id) {
      const norm = id.split('?')[0].replace(/\\/g, '/');
      if (norm !== zhPath && norm !== enPath) return null;
      const pair = ensureCompiled();
      if (!pair) return null;
      return {
        code: norm === zhPath ? pair.zhCode : pair.enCode,
        map: null,
      };
    },
  };
}

const EMBED_SKIP_STANDALONE_RE = /^frontend\/dist\/assets\/standalone-[^/]+\.js$/;

function isStandaloneOnlySourceId(id: string): boolean {
  const norm = id.replace(/\\/g, '/');
  return (
    norm.includes('/src/lib/standalone/') ||
    norm.endsWith('/src/lib/standalone-bridge-state.ts') ||
    norm.endsWith('/src/lib/standalone-runtime.ts') ||
    norm.endsWith('/src/lib/proxy-standalone.ts') ||
    norm.endsWith('/src/lib/probe-standalone.ts') ||
    norm.endsWith('/src/lib/subscription-standalone.ts') ||
    norm.endsWith('/src/lib/speedtest-standalone.ts') ||
    norm.endsWith('/src/lib/bridge/setup-helpers.ts')
  );
}

function emitPackedEmbedBundlePlugin(): Plugin {
  const LZMA1_DICT_BYTES = 3 * 1024 * 1024;
  const compressPackedBundle = (raw: Buffer): Buffer => {
    const maxBuffer = 64 * 1024 * 1024;
    const dictBytes = Math.max(4096, Math.min(LZMA1_DICT_BYTES, raw.length));
    const rhlzHeader = Buffer.allocUnsafe(8);
    rhlzHeader.write('RHLZ', 0, 'ascii');
    rhlzHeader.writeUInt32BE(raw.length, 4);

    const xzBins =
      process.platform === 'win32'
        ? ['xz', 'C:\\Program Files\\Git\\usr\\bin\\xz.exe']
        : ['xz'];
    for (const bin of xzBins) {
      const res = spawnSync(
        bin,
        ['--format=lzma', `--lzma1=preset=9e,dict=${dictBytes}`, '-c'],
        { input: raw, maxBuffer },
      );
      if (
        res.status === 0 &&
        Buffer.isBuffer(res.stdout) &&
        res.stdout.length >= 13 &&
        res.stdout[0] < 225
      ) {
        return Buffer.concat([rhlzHeader, res.stdout]);
      }
    }

    const pyCode =
      `import lzma,sys;sys.stdout.buffer.write(lzma.compress(sys.stdin.buffer.read(),format=lzma.FORMAT_ALONE,filters=[{"id":lzma.FILTER_LZMA1,"preset":9|lzma.PRESET_EXTREME,"dict_size":${dictBytes}}]))`;
    for (const py of ['python3', 'python']) {
      const res = spawnSync(py, ['-c', pyCode], { input: raw, maxBuffer });
      if (
        res.status === 0 &&
        Buffer.isBuffer(res.stdout) &&
        res.stdout.length >= 13 &&
        res.stdout[0] < 225
      ) {
        return Buffer.concat([rhlzHeader, res.stdout]);
      }
    }

    return zlib.gzipSync(raw, { level: 9 });
  };

  let isProd = false;
  return {
    name: 'routehelm-pack-embed-bundle',
    apply: 'build',
    configResolved(config) {
      isProd = config.mode === 'production';
    },
    generateBundle(_options, bundle) {
      if (!isProd) return;
      const standaloneChunks = new Set<string>();
      for (const [fileName, out] of Object.entries(bundle)) {
        if (out.type === 'chunk' && /^assets\/standalone-[^/]+\.js$/.test(fileName)) {
          standaloneChunks.add(fileName);
        }
      }
      for (const [fileName, out] of Object.entries(bundle)) {
        if (out.type !== 'chunk' || standaloneChunks.has(fileName)) continue;
        for (const imp of out.imports) {
          if (standaloneChunks.has(imp)) {
            this.error(
              `Embedded production chunk "${fileName}" statically imports standalone-only chunk "${imp}"`,
            );
          }
        }
        for (const modId of Object.keys(out.modules)) {
          if (isStandaloneOnlySourceId(modId)) {
            this.error(
              `Standalone-only module "${modId}" leaked into embedded production chunk "${fileName}"`,
            );
          }
        }
      }
    },
    closeBundle() {
      if (!isProd) return;
      const distDir = path.resolve(__dirname, 'dist');
      if (!fs.existsSync(distDir)) return;
      const entries: Array<{ rel: string; data: Buffer }> = [];
      const walk = (dir: string) => {
        for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
          const full = path.join(dir, ent.name);
          if (ent.isDirectory()) walk(full);
          else {
            const rel = 'frontend/dist/' + path.relative(distDir, full).replace(/\\/g, '/');
            if (EMBED_SKIP_STANDALONE_RE.test(rel)) continue;
            entries.push({ rel, data: fs.readFileSync(full) });
          }
        }
      };
      walk(distDir);
      entries.sort((a, b) => (a.rel < b.rel ? -1 : a.rel > b.rel ? 1 : 0));
      const parts: Buffer[] = [Buffer.from('RHPK', 'ascii')];
      for (const e of entries) {
        const nameBuf = Buffer.from(e.rel, 'utf8');
        const nameLen = Buffer.allocUnsafe(4);
        nameLen.writeUInt32BE(nameBuf.length, 0);
        const dataLen = Buffer.allocUnsafe(4);
        dataLen.writeUInt32BE(e.data.length, 0);
        parts.push(nameLen, nameBuf, dataLen, e.data);
      }
      const packed = compressPackedBundle(Buffer.concat(parts));
      const outDir = path.resolve(__dirname, 'dist-embed');
      fs.mkdirSync(outDir, { recursive: true });
      fs.rmSync(path.join(outDir, 'assets.rhpack.gz'), { force: true });
      fs.writeFileSync(path.join(outDir, 'assets.rhpack.bin'), packed);
    },
  };
}

export default defineConfig({
  server: {
    host: '127.0.0.1',
    port: vitePort,
    strictPort: true,
    hmr: {
      host: '127.0.0.1',
      port: vitePort,
    },
    fs: {
      allow: [path.resolve(__dirname, '..')],
    },
  },
  optimizeDeps: {
    entries: ['index.html'],
    exclude: ['@wailsio/runtime'],
    include: [
      'react',
      'react-dom',
      'react-dom/client',
      'react/jsx-runtime',
      'react/jsx-dev-runtime',
    ],
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, 'src'),
      '@bindings': bindingsDir,
      '@spec-tokens': path.resolve(__dirname, '../.spec/tokens.css'),
      'rehype-raw': path.resolve(__dirname, 'src/lib/rehype-raw-noop.ts'),
      'rehype-harden': path.resolve(__dirname, 'src/lib/rehype-harden-noop.ts'),
      'remark-gfm': path.resolve(__dirname, 'src/lib/remark-gfm-parse-only.ts'),
    },
  },
  esbuild: {
    legalComments: 'none',
    drop: ['debugger'],
  },
  build: {
    target: 'es2022',
    minify: 'esbuild',
    outDir: 'dist',
    emptyOutDir: true,
    reportCompressedSize: false,
    chunkSizeWarningLimit: 1000,
    rollupOptions: {
      output: {
        chunkFileNames(chunkInfo) {
          if (
            chunkInfo.moduleIds.length > 0 &&
            chunkInfo.moduleIds.every(isStandaloneOnlySourceId)
          ) {
            return 'assets/standalone-[name]-[hash].js';
          }
          return 'assets/[name]-[hash].js';
        },
        manualChunks(id) {
          const norm = id.replace(/\\/g, '/');
          if (norm.endsWith('/src/lib/locales/zh-CN.ts')) {
            return 'locale-zh-CN';
          }
          if (norm.includes('vite/preload-helper') || norm.includes('commonjsHelpers')) {
            return 'vendor-core';
          }
          if (!norm.includes('/node_modules/')) return undefined;
          if (
            norm.includes('/@base-ui/') ||
            norm.includes('/@floating-ui/') ||
            norm.includes('/tabbable/')
          ) {
            return 'vendor-ui';
          }
          if (
            norm.includes('/react/') ||
            norm.includes('/react-dom/') ||
            norm.includes('/scheduler/') ||
            norm.includes('/use-sync-external-store/') ||
            norm.includes('/tailwind-merge/') ||
            norm.includes('/clsx/') ||
            norm.includes('/class-variance-authority/')
          ) {
            return 'vendor-core';
          }
          if (
            norm.includes('/lucide-react/')
          ) {
            return 'vendor-icons';
          }
          if (
            norm.includes('/hast-util-to-html/') ||
            norm.includes('/hast-util-whitespace/') ||
            norm.includes('/property-information/') ||
            norm.includes('/stringify-entities/') ||
            norm.includes('/html-void-elements/') ||
            norm.includes('/comma-separated-tokens/') ||
            norm.includes('/space-separated-tokens/') ||
            norm.includes('/character-entities') ||
            norm.includes('/ccount/') ||
            norm.includes('/zwitch/')
          ) {
            return 'vendor-hast';
          }
          if (
            norm.includes('/@shikijs/core/') ||
            norm.includes('/@shikijs/engine-javascript/') ||
            norm.includes('/@shikijs/themes/') ||
            norm.includes('/@shikijs/vscode-textmate/') ||
            norm.includes('/@shikijs/primitive/') ||
            norm.includes('/oniguruma-to-es/') ||
            norm.includes('/oniguruma-parser/') ||
            norm.includes('/regex-recursion/') ||
            norm.includes('/regex/') ||
            norm.includes('/regex-utilities/') ||
            /\/@shikijs\/langs\/dist\/(shellscript|json|yaml|toml|ini|diff|docker)\.mjs$/.test(norm)
          ) {
            return 'vendor-shiki';
          }
          if (norm.includes('/@shikijs/langs/')) return undefined;
          if (
            norm.includes('/streamdown/') ||
            norm.includes('/remend/') ||
            norm.includes('/remark-') ||
            norm.includes('/rehype-') ||
            norm.includes('/unified/') ||
            norm.includes('/micromark') ||
            norm.includes('/mdast-') ||
            norm.includes('/hast-') ||
            norm.includes('/unist-') ||
            norm.includes('/marked/') ||
            norm.includes('/vfile/')
          ) {
            return 'vendor-markdown';
          }
          if (norm.includes('/@xterm/')) return 'vendor-xterm';
          return undefined;
        },
      },
    },
  },
  plugins: [
    cfsmPreviewPlugin(),
    react(),
    lucideDirectImportsPlugin(),
    dedupeLocaleKeysPlugin(),
    tailwindcss(),
    ...(useWailsPlugin ? [wails('./bindings')] : []),
    emitPackedEmbedBundlePlugin(),
  ],
});
