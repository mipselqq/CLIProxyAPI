import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';

let html = readFileSync(process.argv[2], 'utf8');
if (createHash('sha256').update(html).digest('hex') !== 'd3fdd62f5d33c3fd78fd0d40d14661671789381e67be424bb6280f6b1cc9521f') {
  throw new Error('Expected the original Management Center v1.29.6 build');
}

function replace(source, replacement) {
  if (html.split(source).length !== 2) throw new Error(`Unexpected panel layout: ${source}`);
  html = html.replace(source, () => replacement);
}

const tile = '(0,V.jsx)(gR,{label:e(`siwc.bind`),caption:e(`siwc.tile_caption`),icon:YC,index:ee.length+te+1,onOpen:_})';
replace(tile, tile + ',(0,V.jsx)(gR,{label:`ChatGPT`,caption:`Connect a ChatGPT account instead`,icon:YC,index:ee.length+te+2,onOpen:()=>{u({kind:`chatgpt`});f(!0)}})');
const dialog = 'h>0&&(0,V.jsx)(sle,{open:p,onClose:()=>m(!1),onViewAuthFiles:j},h)';
replace(dialog, dialog + ',d&&l?.kind===`chatgpt`&&(0,V.jsx)(sle,{open:!0,onClose:A,onViewAuthFiles:j,standalone:!0},`chatgpt`)');
replace('function sle({open:e,onClose:t,onViewAuthFiles:n})', 'function sle({open:e,onClose:t,onViewAuthFiles:n,standalone=false})');
replace('return Ub.list().then(t=>{if(!e||!n())return;let r=Ace(t.files);',
  'if(standalone){u(`chatgpt`);return()=>{e=!1;r()}}return Ub.list().then(t=>{if(!e||!n())return;let r=Ace(t.files);');
replace('let t=_ne(),n=Mce(', 'let t=_ne(standalone),n=Mce(');
replace('function _ne(){let e=W.captureConnection();return{start:t=>e.post(`/oauth/siwc/bind`,{name:t})',
  'function _ne(standalone){let e=W.captureConnection();return{start:t=>standalone?e.post(`/oauth/chatgpt?is_webui=true`,{}):e.post(`/oauth/siwc/bind`,{name:t})');
replace('t.flow!==`siwc_bind`', 't.flow!==(standalone?`chatgpt`:`siwc_bind`)');
replace('title:r(`siwc.title`),caption:`Codex · ${r(`auth_login.method_browser`)}`',
  'title:standalone?`ChatGPT`:r(`siwc.title`),caption:standalone?`T3 Code · ${r(`auth_login.method_browser`)}`:`Codex · ${r(`auth_login.method_browser`)}`');
replace('children:r(`siwc.intro`)}),(0,V.jsx)(cle,{targets:a',
  'children:standalone?(i.language.startsWith(`ru`)?`Добавить аккаунт ChatGPT в CLIProxyAPI без входа в Codex. При авторизации приложение будет указано как T3 Code.`:`Connect ChatGPT directly to CLIProxyAPI without Codex login. The authorization screen will name the app T3 Code.`):r(`siwc.intro`)}),!standalone&&(0,V.jsx)(cle,{targets:a');
replace('children:r(`siwc.ok`)', 'children:standalone?(i.language.startsWith(`ru`)?`Аккаунт ChatGPT добавлен`:`ChatGPT account added`):r(`siwc.ok`)');
process.stdout.write(html);
