var Lu=Object.defineProperty;var js=E=>{throw TypeError(E)};var Ou=(E,k,P)=>k in E?Lu(E,k,{enumerable:!0,configurable:!0,writable:!0,value:P}):E[k]=P;var N=(E,k,P)=>Ou(E,typeof k!="symbol"?k+"":k,P),Ii=(E,k,P)=>k.has(E)||js("Cannot "+P);var d=(E,k,P)=>(Ii(E,k,"read from private field"),P?P.call(E):k.get(E)),j=(E,k,P)=>k.has(E)?js("Cannot add the same private member more than once"):k instanceof WeakSet?k.add(E):k.set(E,P),L=(E,k,P,J)=>(Ii(E,k,"write to private field"),J?J.call(E,P):k.set(E,P),P),K=(E,k,P)=>(Ii(E,k,"access private method"),P);import{r as re,j as $,N as On,n as Nn,c as yr,cF as Di,q as Nu,cW as Mu,e as ju,s as Du,d_ as Fu,d7 as Ds,d8 as Uu,d9 as Hu,d3 as Vu,en as zu,eo as Bu,C as Ku,aZ as qu,ar as Gu,ay as Li,as as ea,bs as Oi,cE as Yu,ad as Wu}from"./index-BY0_hgbN.js";import{c as Zu}from"./passkey-D1r2CVh2.js";import{A as Ju}from"./arrow-right-JMM6RWOl.js";import{A as Fs}from"./arrow-left-CyfZ4W9-.js";var Us={},Hs;function Qu(){var ws,fr,Pn,qn,dr,hr,vr,pn,pr,ut,Vr,gn,jt,Qt,gr,Gn,oe,Fi,na,Ui,zs,Bs,_r,Xu,ra,ys,_s,gt,zr,kt,Yn,rt,mt,at,bt,en,Wn,In,mr,Br,Kr,mn,Ea,se,Ks,qs,Hi,Gs,Vi,aa,Pa,zi,Bi,Dt,bn,Ft,Zn,qr,Sa,_i,wn,Et;if(Hs)return Us;Hs=1;const E=!1;var k=Array.isArray,P=Array.prototype.indexOf,J=Array.prototype.includes,$e=Array.from,Me=Object.keys,A=Object.defineProperty,ge=Object.getOwnPropertyDescriptor,ue=Object.getOwnPropertyDescriptors,me=Object.prototype,Ue=Array.prototype,ae=Object.getPrototypeOf,le=Object.isExtensible;const Re=()=>{};function Ee(e){for(var t=0;t<e.length;t++)e[t]()}function Y(){var e,t,n=new Promise((r,a)=>{e=r,t=a});return{promise:n,resolve:e,reject:t}}const de=2,ht=4,Te=8,$t=1<<24,Pe=16,fe=32,Ie=64,wt=128,ze=256,Be=512,ce=1024,ye=2048,Ke=4096,et=8192,Le=16384,Ht=32768,Rt=1<<25,Vt=65536,Mn=1<<17,Qn=1<<18,an=1<<19,xr=1<<20,on=65536,sn=1<<21,ln=1<<22,Pt=1<<23,cn=Symbol("$state"),er=Symbol("component"),La=Symbol("legacy props"),tr=Symbol(""),jn=Symbol("attributes"),kr=Symbol("class"),Er=Symbol("style"),_n=Symbol("text"),xn=Symbol("form reset"),kn=new class extends Error{constructor(){super(...arguments);N(this,"name","StaleReactionError");N(this,"message","The reaction that called `getAbortSignal()` was re-run or destroyed")}},En=!!((ws=globalThis.document)!=null&&ws.contentType)&&globalThis.document.contentType.includes("xml"),Sn=3,Cn=8;function Sr(e){return e===this.v}function Cr(e,t){return e!=e?t==t:e!==t||e!==null&&typeof e=="object"||typeof e=="function"}function ia(e){return!Cr(e,this.v)}function oa(e){throw new Error("https://svelte.dev/e/lifecycle_outside_component")}function F(){throw new Error("https://svelte.dev/e/async_derived_orphan")}function yt(e){throw new Error("https://svelte.dev/e/effect_in_teardown")}function It(){throw new Error("https://svelte.dev/e/effect_in_unowned_derived")}function Lt(e){throw new Error("https://svelte.dev/e/effect_orphan")}function An(){throw new Error("https://svelte.dev/e/effect_update_depth_exceeded")}function nr(){throw new Error("https://svelte.dev/e/hydration_failed")}function un(){throw new Error("https://svelte.dev/e/state_descriptors_fixed")}function Ar(){throw new Error("https://svelte.dev/e/state_prototype_fixed")}function Ys(){throw new Error("https://svelte.dev/e/state_unsafe_mutation")}function Ws(){throw new Error("https://svelte.dev/e/svelte_boundary_reset_onerror")}let Zs=!1;const Js=1,Xs=2,Oa="[",Ki="[!",qi="[?",Gi="]",Dn={},Oe=Symbol("uninitialized"),Yi="http://www.w3.org/1999/xhtml",Qs="http://www.w3.org/2000/svg",el="http://www.w3.org/1998/Math/MathML",tl="@attach";let We=null;function rr(e){We=e}function fn(e,t=!1,n){We={p:We,i:!1,c:null,e:null,s:e,x:null,r:H,l:null}}function dn(e){var t=We,n=t.e;if(n!==null){t.e=null;for(var r of n)Io(r)}return e!==void 0&&(t.x=e),t.i=!0,We=t.p,Na(e)}function Na(e={}){return A(e,er,{value:!0}),e}function Wi(){return!0}let Fn=[];function Zi(){var e=Fn;Fn=[],Ee(e)}function zt(e){if(Fn.length===0&&!Ir){var t=Fn;queueMicrotask(()=>{t===Fn&&Zi()})}Fn.push(e)}function nl(){for(;Fn.length>0;)Zi()}function rl(){console.warn("https://svelte.dev/e/derived_inert")}function Tr(e){console.warn("https://svelte.dev/e/hydration_mismatch")}function al(){console.warn("https://svelte.dev/e/select_multiple_invalid_value")}function il(){console.warn("https://svelte.dev/e/svelte_boundary_reset_noop")}let U=!1;function Bt(e){U=e}let z;function tt(e){if(e===null)throw Tr(),Dn;return z=e}function Un(){return tt(qt(z))}function Ne(e){if(U){if(qt(z)!==null)throw Tr(),Dn;z=e}}function Ma(e=1){if(U){for(var t=e,n=z;t--;)n=qt(n);z=n}}function ja(e=!0){for(var t=0,n=z;;){if(n.nodeType===Cn){var r=n.data;if(r===Gi){if(t===0)return n;t-=1}else(r===Oa||r===Ki||r[0]==="["&&!isNaN(Number(r.slice(1))))&&(t+=1)}var a=qt(n);e&&n.remove(),n=a}}function Ji(e){if(!e||e.nodeType!==Cn)throw Tr(),Dn;return e.data}function hn(e){if(typeof e!="object"||e===null||cn in e||er in e)return e;const t=ae(e);if(t!==me&&t!==Ue)return e;var n=new Map,r=k(e),a=G(0),o=zn,l=s=>{if(zn===o)return s();var f=q,u=zn;_t(null),So(o);var h=s();return _t(f),So(u),h};return r&&n.set("length",G(e.length)),new Proxy(e,{defineProperty(s,f,u){(!("value"in u)||u.configurable===!1||u.enumerable===!1||u.writable===!1)&&un();var h=n.get(f);return h===void 0?l(()=>{var m=G(u.value);return n.set(f,m),m}):C(h,u.value,!0),!0},deleteProperty(s,f){var u=n.get(f);if(u===void 0){if(f in s){const h=l(()=>G(Oe));n.set(f,h),Or(a)}}else C(u,Oe),Or(a);return!0},get(s,f,u){var p;if(f===cn)return e;var h=n.get(f),m=f in s;if(h===void 0&&(!m||(p=ge(s,f))!=null&&p.writable)&&(h=l(()=>{var b=hn(m?s[f]:Oe),w=G(b);return w}),n.set(f,h)),h!==void 0){var g=i(h);return g===Oe?void 0:g}return Reflect.get(s,f,u)},getOwnPropertyDescriptor(s,f){var u=Reflect.getOwnPropertyDescriptor(s,f);if(u&&"value"in u){var h=n.get(f);h&&(u.value=i(h))}else if(u===void 0){var m=n.get(f),g=m==null?void 0:m.v;if(m!==void 0&&g!==Oe)return{enumerable:!0,configurable:!0,value:g,writable:!0}}return u},has(s,f){var g;if(f===cn)return!0;var u=n.get(f),h=u!==void 0&&u.v!==Oe||Reflect.has(s,f);if(u!==void 0||H!==null&&(!h||(g=ge(s,f))!=null&&g.writable)){u===void 0&&(u=l(()=>{var p=h?hn(s[f]):Oe,b=G(p);return b}),n.set(f,u));var m=i(u);if(m===Oe)return!1}return h},set(s,f,u,h){var Ce;var m=n.get(f),g=f in s;if(r&&f==="length")for(var p=u;p<m.v;p+=1){var b=n.get(p+"");b!==void 0?C(b,Oe):p in s&&(b=l(()=>G(Oe)),n.set(p+"",b))}if(m===void 0)(!g||(Ce=ge(s,f))!=null&&Ce.writable)&&(m=l(()=>G(void 0)),C(m,hn(u)),n.set(f,m));else{g=m.v!==Oe;var w=l(()=>hn(u));C(m,w)}var V=Reflect.getOwnPropertyDescriptor(s,f);if(V!=null&&V.set&&V.set.call(h,u),!g){if(r&&typeof f=="string"){var M=n.get("length"),X=Number(f);Number.isInteger(X)&&X>=M.v&&C(M,X+1)}Or(a)}return!0},ownKeys(s){i(a);var f=Reflect.ownKeys(s).filter(m=>{var g=n.get(m);return g===void 0||g.v!==Oe});for(var[u,h]of n)h.v!==Oe&&!(u in s)&&f.push(u);return f},setPrototypeOf(){Ar()}})}function Xi(e){try{if(e!==null&&typeof e=="object"&&cn in e)return e[cn]}catch{}return e}function Qi(e,t){return Object.is(Xi(e),Xi(t))}var Hn,Da,eo,to,no;function Fa(){if(Hn===void 0){Hn=window,Da=document,eo=/Firefox/.test(navigator.userAgent);var e=Element.prototype,t=Node.prototype,n=Text.prototype;to=ge(t,"firstChild").get,no=ge(t,"nextSibling").get,le(e)&&(e[kr]=void 0,e[jn]=null,e[Er]=void 0,e.__e=void 0),le(n)&&(n[_n]=void 0)}}function Kt(e=""){return document.createTextNode(e)}function st(e){return to.call(e)}function qt(e){return no.call(e)}function He(e,t){if(!U)return st(e);var n=st(z);if(n===null)n=z.appendChild(Kt());else if(t&&n.nodeType!==Sn){var r=Kt();return n==null||n.before(r),tt(r),r}return t&&sa(n),tt(n),n}function ar(e,t=!1){if(!U){var n=st(e);return n instanceof Comment&&n.data===""?qt(n):n}if(t){if((z==null?void 0:z.nodeType)!==Sn){var r=Kt();return z==null||z.before(r),tt(r),r}sa(z)}return z}function ir(e,t=!1){if(!U)return st(e);var n=He(e,t);return Ne(e),n}function _e(e,t=1,n=!1){let r=U?z:e;for(var a;t--;)a=r,r=qt(r);if(!U)return r;if(n){if((r==null?void 0:r.nodeType)!==Sn){var o=Kt();return r===null?a==null||a.after(o):r.before(o),tt(o),o}sa(r)}return tt(r),r}function ol(e){e.textContent=""}function Ua(e,t,n){return t==null||t===Yi?document.createElement(e):document.createElementNS(t,e)}function sa(e){if(e.nodeValue.length<65536)return;let t=e.nextSibling;for(;t!==null&&t.nodeType===Sn;)t.remove(),e.nodeValue+=t.nodeValue,t=e.nextSibling}function sl(e){var t=H;if(t===null)return q.f|=Pt,e;if((t.f&Ht)===0&&(t.f&ht)===0)throw e;Gt(e,t)}function Gt(e,t){if(!(t!==null&&(t.f&Le)!==0)){for(;t!==null;){if((t.f&wt)!==0&&(t.f&(Le|Rt))===0){if((t.f&Ht)===0)throw e;try{t.b.error(e);return}catch(n){e=n}}t=t.parent}throw e}}const ll=-7169;function Ae(e,t){e.f=e.f&ll|t}function Ha(e){(e.f&Be)!==0||e.deps===null?Ae(e,ce):Ae(e,Ke)}function ro(e){if(e!==null)for(const t of e)(t.f&de)===0||(t.f&on)===0||(t.f^=on,ro(t.deps))}function ao(e,t,n){(e.f&ye)!==0?t.add(e):(e.f&Ke)!==0&&n.add(e),ro(e.deps),Ae(e,ce)}function io(e,t,n){if(e==null)return t(void 0),Re;const r=jr(()=>e.subscribe(t,n));return r.unsubscribe?()=>r.unsubscribe():r}const or=[];function cl(e,t=Re){let n=null;const r=new Set;function a(s){if(Cr(e,s)&&(e=s,n)){const f=!or.length;for(const u of r)u[1](),or.push(u,e);if(f){for(let u=0;u<or.length;u+=2)or[u][0](or[u+1]);or.length=0}}}function o(s){a(s(e))}function l(s,f=Re){const u=[s,f];return r.add(u),r.size===1&&(n=t(a,o)||Re),s(e),()=>{r.delete(u),r.size===0&&n&&(n(),n=null)}}return{set:a,update:o,subscribe:l}}function $r(e){let t;return io(e,n=>t=n)(),t}let Va=Symbol("unmounted");function oo(e,t,n){const r=n[t]??(n[t]={store:null,source:yo(void 0),unsubscribe:Re});if(r.store!==e&&!(Va in n))if(r.unsubscribe(),r.store=e??null,e==null)r.source.v=void 0,r.unsubscribe=Re;else{var a=!0;r.unsubscribe=io(e,o=>{a?r.source.v=o:C(r.source,o)}),a=!1}return e&&Va in n?$r(e):i(r.source)}function ul(){const e={};function t(){ha(()=>{for(var n in e)e[n].unsubscribe();A(e,Va,{enumerable:!1,value:!0})})}return[e,t]}function fl(e,t){if(t){const n=document.body;e.autofocus=!0,zt(()=>{document.activeElement===n&&e.focus()})}}let so=!1;function lo(){so||(so=!0,document.addEventListener("reset",e=>{Promise.resolve().then(()=>{var t;if(!e.defaultPrevented)for(const n of e.target.elements)(t=n[xn])==null||t.call(n)})},{capture:!0}))}function sr(e){var t=q,n=H;_t(null),Wt(null);try{return e()}finally{_t(t),Wt(n)}}function dl(e,t,n,r=n){e.addEventListener(t,()=>sr(n));const a=e[xn];a?e[xn]=()=>{a(),r(!0)}:e[xn]=()=>r(!0),lo()}function co(e,t,n,r){const a=za;var o=e.filter(p=>!p.settled),l=t.map(a);if(n.length===0&&o.length===0){r(l);return}var s=H,f=hl(),u=o.length===1?o[0].promise:o.length>1?Promise.all(o.map(p=>p.promise)):null;function h(p){if((s.f&Le)===0){f();try{r([...l,...p])}catch(b){Gt(b,s)}la()}}var m=uo();if(n.length===0){u.then(()=>h([])).finally(m);return}function g(){Promise.all(n.map(p=>vl(p))).then(h).catch(p=>Gt(p,s)).finally(m)}u?u.then(()=>{f(),g(),la()}):g()}function hl(){var e=H,t=q,n=We,r=R;return function(o=!0){Wt(e),_t(t),rr(n),o&&(e.f&Le)===0&&(r==null||r.activate(),r==null||r.apply())}}function la(e=!0){Wt(null),_t(null),rr(null),e&&(R==null||R.deactivate())}function uo(){var e=H,t=e.b,n=R,r=!!(t!=null&&t.is_rendered());return t==null||t.update_pending_count(1,n),n.increment(r,e),()=>{t==null||t.update_pending_count(-1,n),n.decrement(r,e)}}function za(e){var t=de|ye;return H!==null&&(H.f|=an),{ctx:We,deps:null,effects:null,equals:Sr,f:t,fn:e,reactions:null,rv:0,v:Oe,wv:0,parent:H,ac:null}}const Rr=Symbol("obsolete");function vl(e,t,n){let r=H;r===null&&F();var a=void 0,o=Lr(Oe),l=!q,s=new Set;return Cl(()=>{var p,b;var f=H,u=Y();a=u.promise;try{Promise.resolve(e()).then(u.resolve,w=>{w!==kn&&u.reject(w)}).finally(la)}catch(w){u.reject(w),la()}var h=R;if(l){if((f.f&Ht)!==0)var m=uo();if((p=r.b)!=null&&p.is_rendered())(b=h.async_deriveds.get(f))==null||b.reject(Rr);else for(const w of s.values())w.reject(Rr);s.add(u),h.async_deriveds.set(f,u)}const g=(w,V=void 0)=>{m==null||m(),s.delete(u),V!==Rr&&(h.activate(),V?(o.f|=Pt,fa(o,V)):((o.f&Pt)!==0&&(o.f^=Pt),fa(o,w)),h.deactivate())};u.promise.then(g,w=>g(null,w||"unknown"))}),ha(()=>{for(const f of s)f.reject(Rr)}),new Promise(f=>{function u(h){function m(){h===a?f(o):u(a)}h.then(m,m)}u(a)})}function nt(e){const t=za(e);return ko(t),t}function pl(e){var t=e.effects;if(t!==null){e.effects=null;for(var n=0;n<t.length;n+=1)Ge(t[n])}}function Ba(e){var t,n=H,r=e.parent;if(!vn&&r!==null&&e.v!==Oe&&(r.f&(Le|et))!==0)return rl(),e.v;Wt(r);try{e.f&=~on,pl(e),t=To(e)}finally{Wt(n)}return t}function fo(e){var t=Ba(e);if(!e.equals(t)&&(e.wv=Co(),(!(R!=null&&R.is_fork)||e.deps===null)&&(R!==null?(R.capture(e,t,!0),Pr==null||Pr.capture(e,t,!0)):e.v=t,e.deps===null))){Ae(e,ce);return}vn||(qe!==null?(Za()||R!=null&&R.is_fork)&&qe.set(e,t):Ha(e))}function gl(e){var t;if(e.effects!==null)for(const n of e.effects)(n.teardown||n.ac)&&((t=n.teardown)==null||t.call(n),n.ac!==null&&sr(()=>{n.ac.abort(kn),n.ac=null}),n.fn!==null&&(n.teardown=Re),Mr(n,0),Xa(n))}function ho(e){if(e.effects!==null)for(const t of e.effects)t.teardown&&t.fn!==null&&ur(t)}let Ka=null,lr=null,R=null,Pr=null,qe=null,qa=null,Ir=!1,Ga=!1,cr=null,ca=null;var vo=0;let ml=1;const ka=class ka{constructor(){j(this,oe);N(this,"id",ml++);j(this,fr,!1);N(this,"linked",!0);j(this,Pn,null);j(this,qn,null);N(this,"async_deriveds",new Map);N(this,"current",new Map);N(this,"previous",new Map);j(this,dr,new Set);j(this,hr,new Set);j(this,vr,0);j(this,pn,new Map);j(this,pr,null);j(this,ut,[]);j(this,Vr,[]);j(this,gn,new Set);j(this,jt,new Set);j(this,Qt,new Map);j(this,gr,new Set);N(this,"is_fork",!1);j(this,Gn,!1);lr===null?Ka=lr=this:(L(lr,qn,this),L(this,Pn,lr)),lr=this}skip_effect(t){d(this,Qt).has(t)||d(this,Qt).set(t,{d:[],m:[]}),d(this,gr).delete(t)}unskip_effect(t,n=r=>this.schedule(r)){var r=d(this,Qt).get(t);if(r){d(this,Qt).delete(t);for(var a of r.d)Ae(a,ye),n(a);for(a of r.m)Ae(a,Ke),n(a)}d(this,gr).add(t)}capture(t,n,r=!1){t.v!==Oe&&!this.previous.has(t)&&this.previous.set(t,t.v),(t.f&Pt)===0&&(this.current.set(t,[n,r]),qe==null||qe.set(t,n)),this.is_fork||(t.v=n)}activate(){R=this}deactivate(){R=null,qe=null}flush(){try{Ga=!0,R=this,K(this,oe,na).call(this)}finally{vo=0,qa=null,cr=null,ca=null,Ga=!1,R=null,qe=null,Yt.clear()}}discard(){var t;for(const n of d(this,hr))n(this);d(this,hr).clear();for(const n of this.async_deriveds.values())n.reject(Rr);K(this,oe,ra).call(this),(t=d(this,pr))==null||t.resolve()}register_created_effect(t){d(this,Vr).push(t)}increment(t,n){if(L(this,vr,d(this,vr)+1),t){let r=d(this,pn).get(n)??0;d(this,pn).set(n,r+1)}}decrement(t,n){if(L(this,vr,d(this,vr)-1),t){let r=d(this,pn).get(n)??0;r===1?d(this,pn).delete(n):d(this,pn).set(n,r-1)}d(this,Gn)||(L(this,Gn,!0),zt(()=>{L(this,Gn,!1),this.linked&&this.flush()}))}transfer_effects(t,n){for(const r of t)d(this,gn).add(r);for(const r of n)d(this,jt).add(r);t.clear(),n.clear()}oncommit(t){d(this,dr).add(t)}ondiscard(t){d(this,hr).add(t)}settled(){return(d(this,pr)??L(this,pr,Y())).promise}static ensure(){if(R===null){const t=R=new ka;!Ga&&!Ir&&zt(()=>{d(t,fr)||t.flush()})}return R}apply(){{qe=null;return}}schedule(t){var a;if(qa=t,(a=t.b)!=null&&a.is_pending&&(t.f&(ht|Te|$t))!==0&&(t.f&Ht)===0){t.b.defer_effect(t);return}for(var n=t;n.parent!==null;){n=n.parent;var r=n.f;if(cr!==null&&n===H&&(q===null||(q.f&de)===0))return;if((r&(Ie|fe))!==0){if((r&ce)===0)return;n.f^=ce}}d(this,ut).push(n)}};fr=new WeakMap,Pn=new WeakMap,qn=new WeakMap,dr=new WeakMap,hr=new WeakMap,vr=new WeakMap,pn=new WeakMap,pr=new WeakMap,ut=new WeakMap,Vr=new WeakMap,gn=new WeakMap,jt=new WeakMap,Qt=new WeakMap,gr=new WeakMap,Gn=new WeakMap,oe=new WeakSet,Fi=function(){if(this.is_fork)return!0;for(const r of d(this,pn).keys()){for(var t=r,n=!1;t.parent!==null;){if(d(this,Qt).has(t)){n=!0;break}t=t.parent}if(!n)return!0}return!1},na=function(){var f,u,h,m;L(this,fr,!0),vo++>1e3&&(K(this,oe,ra).call(this),bl());for(const g of d(this,gn))d(this,jt).delete(g),Ae(g,ye),this.schedule(g);for(const g of d(this,jt))Ae(g,Ke),this.schedule(g);const t=d(this,ut);L(this,ut,[]),this.apply();var n=cr=[],r=[],a=ca=[];for(const g of t)try{K(this,oe,Ui).call(this,g,n,r)}catch(p){throw bo(g),K(this,oe,Fi).call(this)||this.discard(),p}if(R=null,a.length>0){var o=ka.ensure();for(const g of a)o.schedule(g)}if(cr=null,ca=null,K(this,oe,Fi).call(this)){K(this,oe,_r).call(this,r),K(this,oe,_r).call(this,n);for(const[g,p]of d(this,Qt))mo(g,p);a.length>0&&K(f=R,oe,na).call(f);return}const l=K(this,oe,zs).call(this);if(l){K(this,oe,_r).call(this,r),K(this,oe,_r).call(this,n),K(u=l,oe,Bs).call(u,this);return}d(this,gn).clear(),d(this,jt).clear();for(const g of d(this,dr))g(this);d(this,dr).clear(),Pr=this,po(r),po(n),Pr=null,(h=d(this,pr))==null||h.resolve();var s=R;if(d(this,vr)===0&&(d(this,ut).length===0||s!==null)&&K(this,oe,ra).call(this),d(this,ut).length>0)if(s!==null){const g=s;d(g,ut).push(...d(this,ut).filter(p=>!d(g,ut).includes(p)))}else s=this;s!==null&&(Yt.clear(),K(m=s,oe,na).call(m))},Ui=function(t,n,r){t.f^=ce;for(var a=t.first;a!==null;){var o=a.f,l=(o&(fe|Ie))!==0,s=l&&(o&ce)!==0,f=s||(o&et)!==0||d(this,Qt).has(a);if(!f&&a.fn!==null){l?a.f^=ce:(o&ht)!==0?n.push(a):Nr(a)&&((o&Pe)!==0&&d(this,jt).add(a),ur(a));var u=a.first;if(u!==null){a=u;continue}}for(;a!==null;){var h=a.next;if(h!==null){a=h;break}a=a.parent}}},zs=function(){for(var t=d(this,Pn);t!==null;){if(!t.is_fork){for(const[n,[,r]]of this.current)if(t.current.has(n)&&!r)return t}t=d(t,Pn)}return null},Bs=function(t){var r;for(const[a,o]of t.current)!this.previous.has(a)&&t.previous.has(a)&&this.previous.set(a,t.previous.get(a)),this.current.set(a,o);for(const[a,o]of t.async_deriveds){const l=this.async_deriveds.get(a);l&&o.promise.then(l.resolve).catch(l.reject)}t.async_deriveds.clear(),this.transfer_effects(d(t,gn),d(t,jt));const n=a=>{var o=a.reactions;if(o!==null&&!((a.f&de)!==0&&(a.f&(ye|Ke))===0))for(const f of o){var l=f.f;if((l&de)!==0)n(f);else{var s=f;l&(ln|Pe)&&!this.async_deriveds.has(s)&&(d(this,jt).delete(s),Ae(s,ye),this.schedule(s))}}};for(const a of this.current.keys())n(a);this.oncommit(()=>t.discard()),K(r=t,oe,ra).call(r),R=this,K(this,oe,na).call(this)},_r=function(t){for(var n=0;n<t.length;n+=1)ao(t[n],d(this,gn),d(this,jt))},Xu=function(){var m;for(let g=Ka;g!==null;g=d(g,qn)){var t=g.id<this.id,n=[];for(const[p,[b,w]]of this.current){if(g.current.has(p)){var r=g.current.get(p)[0];if(t&&b!==r)g.current.set(p,[b,w]);else continue}n.push(p)}if(t)for(const[p,b]of this.async_deriveds){const w=g.async_deriveds.get(p);w&&b.promise.then(w.resolve).catch(w.reject)}var a=[...g.current.keys()].filter(p=>!g.current.get(p)[1]);if(!(!d(g,fr)||a.length===0)){var o=a.filter(p=>!this.current.has(p));if(o.length===0)t&&g.discard();else if(n.length>0){if(t)for(const p of d(this,gr))g.unskip_effect(p,b=>{var w;(b.f&(Pe|ln))!==0?g.schedule(b):K(w=g,oe,_r).call(w,[b])});g.activate();var l=new Set,s=new Map;for(var f of n)go(f,o,l,s);s=new Map;var u=[...g.current].filter(([p,b])=>{const w=this.current.get(p);return w?w[0]!==b[0]||w[1]!==b[1]:!0}).map(([p])=>p);if(u.length>0)for(const p of d(this,Vr))(p.f&(Le|et|Mn))===0&&Ya(p,u,s)&&((p.f&(ln|Pe))!==0?(Ae(p,ye),g.schedule(p)):d(g,gn).add(p));if(d(g,ut).length>0&&!d(g,Gn)){g.apply();for(var h of d(g,ut))K(m=g,oe,Ui).call(m,h,[],[]);L(g,ut,[])}g.deactivate()}}}},ra=function(){if(this.linked){var t=d(this,Pn),n=d(this,qn);t===null?Ka=n:L(t,qn,n),n===null?lr=t:L(n,Pn,t),this.linked=!1}};let Tn=ka;function he(e){var t=Ir;Ir=!0;try{for(var n;;){if(nl(),R===null)return n;R.flush()}}finally{Ir=t}}function bl(){try{An()}catch(e){Gt(e,qa)}}let Ot=null;function po(e){var t=e.length;if(t!==0){for(var n=0;n<t;){var r=e[n++];if((r.f&(Le|et))===0&&Nr(r)&&(Ot=new Set,ur(r),r.deps===null&&r.first===null&&r.nodes===null&&r.teardown===null&&r.ac===null&&Mo(r),(Ot==null?void 0:Ot.size)>0)){Yt.clear();for(const a of Ot){if((a.f&(Le|et))!==0)continue;const o=[a];let l=a.parent;for(;l!==null;)Ot.has(l)&&(Ot.delete(l),o.push(l)),l=l.parent;for(let s=o.length-1;s>=0;s--){const f=o[s];(f.f&(Le|et))===0&&ur(f)}}Ot.clear()}}Ot=null}}function go(e,t,n,r){if(!n.has(e)&&(n.add(e),e.reactions!==null))for(const a of e.reactions){const o=a.f;(o&de)!==0?go(a,t,n,r):(o&(ln|Pe))!==0&&(o&ye)===0&&Ya(a,t,r)&&(Ae(a,ye),Wa(a))}}function Ya(e,t,n){const r=n.get(e);if(r!==void 0)return r;if(e.deps!==null)for(const a of e.deps){if(J.call(t,a))return!0;if((a.f&de)!==0&&Ya(a,t,n))return n.set(a,!0),!0}return n.set(e,!1),!1}function Wa(e){R.schedule(e)}function mo(e,t){if(!((e.f&fe)!==0&&(e.f&ce)!==0)){(e.f&ye)!==0?t.d.push(e):(e.f&Ke)!==0&&t.m.push(e),Ae(e,ce);for(var n=e.first;n!==null;)mo(n,t),n=n.next}}function bo(e){Ae(e,ce);for(var t=e.first;t!==null;)bo(t),t=t.next}let ua=new Set;const Yt=new Map;let wo=!1;function Lr(e,t){var n={f:0,v:e,reactions:null,equals:Sr,rv:0,wv:0};return n}function G(e,t){const n=Lr(e);return ko(n),n}function yo(e,t=!1,n=!0){const r=Lr(e);return t||(r.equals=ia),r}function C(e,t,n=!1){q!==null&&(!Nt||(q.f&Mn)!==0)&&Wi()&&(q.f&(de|Pe|ln|Mn))!==0&&(Zt===null||!Zt.has(e))&&Ys();let r=n?hn(t):t;return fa(e,r,ca)}function fa(e,t,n=null){if(!e.equals(t)){vn?Yt.set(e,t):Yt.has(e)||Yt.set(e,e.v);var r=Tn.ensure();if(r.capture(e,t),(e.f&de)!==0){const a=e;(e.f&ye)!==0&&Ba(a),qe===null&&Ha(a)}e.wv=Co(),_o(e,ye,n),H!==null&&(H.f&ce)!==0&&(H.f&(fe|Ie))===0&&(xt===null?yl([e]):xt.push(e)),!r.is_fork&&ua.size>0&&!wo&&wl()}return t}function wl(){wo=!1;for(const e of ua){(e.f&ce)!==0&&Ae(e,Ke);let t;try{t=Nr(e)}catch{t=!0}t&&ur(e)}ua.clear()}function Or(e){C(e,e.v+1)}function _o(e,t,n){var r=e.reactions;if(r!==null)for(var a=r.length,o=0;o<a;o++){var l=r[o],s=l.f,f=(s&ye)===0;if(f&&Ae(l,t),(s&Mn)!==0)ua.add(l);else if((s&de)!==0){var u=l;qe==null||qe.delete(u),(s&on)===0&&(s&Be&&(H===null||(H.f&sn)===0)&&(l.f|=on),_o(u,Ke,n))}else if(f){var h=l;(s&Pe)!==0&&Ot!==null&&Ot.add(h),n!==null?n.push(h):Wa(h)}}}let da=!1,vn=!1;function xo(e){vn=e}let q=null,Nt=!1;function _t(e){q=e}let H=null;function Wt(e){H=e}let Zt=null;function ko(e){q!==null&&(Zt??(Zt=new Set)).add(e)}let lt=null,vt=0,xt=null;function yl(e){xt=e}let Eo=1,Vn=0,zn=Vn;function So(e){zn=e}function Co(){return++Eo}function Nr(e){var t=e.f;if((t&ye)!==0)return!0;if(t&de&&(e.f&=~on),(t&Ke)!==0){for(var n=e.deps,r=n.length,a=0;a<r;a++){var o=n[a];if(Nr(o)&&fo(o),o.wv>e.wv)return!0}(t&Be)!==0&&qe===null&&Ae(e,ce)}return!1}function Ao(e,t,n=!0){var r=e.reactions;if(r!==null&&!(Zt!==null&&Zt.has(e)))for(var a=0;a<r.length;a++){var o=r[a];(o.f&de)!==0?Ao(o,t,!1):t===o&&(n?Ae(o,ye):(o.f&ce)!==0&&Ae(o,Ke),Wa(o))}}function To(e){var t=lt,n=vt,r=xt,a=q,o=Zt,l=We,s=Nt,f=zn,u=e.f;lt=null,vt=0,xt=null,q=(u&(fe|Ie))===0?e:null,Zt=null,rr(e.ctx),Nt=!1,zn=++Vn,e.ac!==null&&(sr(()=>{e.ac.abort(kn)}),e.ac=null);try{e.f|=sn;var h=e.fn,m=h();e.f|=Ht;var g=$o(e);if(Wi()&&xt!==null&&!Nt&&g!==null&&(e.f&(de|Ke|ye))===0)for(var p=0;p<xt.length;p++)Ao(xt[p],e);if(a!==null&&a!==e){if(Vn++,a.deps!==null)for(let b=0;b<n;b+=1)a.deps[b].rv=Vn;if(t!==null)for(const b of t)b.rv=Vn;xt!==null&&(r===null?r=xt:r.push(...xt))}return(e.f&Pt)!==0&&(e.f^=Pt),m}catch(b){return $o(e),sl(b)}finally{e.f^=sn,lt=t,vt=n,xt=r,q=a,Zt=o,rr(l),Nt=s,zn=f}}function $o(e){var a;var t=e.deps,n=R==null?void 0:R.is_fork;if(lt!==null){var r;if(n||Mr(e,vt),t!==null&&vt>0)for(t.length=vt+lt.length,r=0;r<lt.length;r++)t[vt+r]=lt[r];else e.deps=t=lt;if(Za()&&(e.f&Be)!==0)for(r=vt;r<t.length;r++)((a=t[r]).reactions??(a.reactions=[])).push(e)}else!n&&t!==null&&vt<t.length&&(Mr(e,vt),t.length=vt);return t}function _l(e,t){let n=t.reactions;if(n!==null){var r=P.call(n,e);if(r!==-1){var a=n.length-1;a===0?n=t.reactions=null:(n[r]=n[a],n.pop())}}if(n===null&&(t.f&de)!==0&&(lt===null||!J.call(lt,t))){var o=t;(o.f&Be)!==0&&(o.f^=Be,o.f&=~on),o.v!==Oe&&Ha(o),o.ac!==null&&sr(()=>{o.ac.abort(kn),o.ac=null,Ae(o,ye)}),gl(o),Mr(o,0)}}function Mr(e,t){var n=e.deps;if(n!==null)for(var r=t;r<n.length;r++)_l(e,n[r])}function ur(e){var t=e.f;if((t&Le)===0){Ae(e,ce);var n=H,r=da;H=e,da=(t&(fe|Ie))===0;try{(t&(Pe|$t))!==0?Al(e):Xa(e),Oo(e);var a=To(e);e.teardown=typeof a=="function"?a:null,e.wv=Eo;var o;E&&Zs&&(e.f&ye)!==0&&e.deps}finally{da=r,H=n}}}async function Bn(){await Promise.resolve(),he()}function i(e){var t=e.f,n=(t&de)!==0;if(q!==null&&!Nt){var r=H!==null&&(H.f&Le)!==0;if(!r&&(Zt===null||!Zt.has(e))){var a=q.deps;if((q.f&sn)!==0)e.rv<Vn&&(e.rv=Vn,lt===null&&a!==null&&a[vt]===e?vt++:lt===null?lt=[e]:lt.push(e));else{q.deps??(q.deps=[]),J.call(q.deps,e)||q.deps.push(e);var o=e.reactions;o===null?e.reactions=[q]:J.call(o,q)||o.push(q)}}}if(vn&&Yt.has(e))return Yt.get(e);if(n){var l=e;if(vn){var s=l.v;return((l.f&ce)===0&&l.reactions!==null||Po(l))&&(s=Ba(l)),Yt.set(l,s),s}var f=(l.f&Be)===0&&!Nt&&q!==null&&(da||(q.f&Be)!==0),u=(l.f&Ht)===0;Nr(l)&&(f&&(l.f|=Be),fo(l)),f&&!u&&(ho(l),Ro(l))}if(qe!=null&&qe.has(e))return qe.get(e);if((e.f&Pt)!==0)throw e.v;return e.v}function Ro(e){if(e.f|=Be,e.deps!==null)for(const t of e.deps)(t.reactions??(t.reactions=[])).push(e),(t.f&de)!==0&&(t.f&Be)===0&&(ho(t),Ro(t))}function Po(e){if(e.v===Oe)return!0;if(e.deps===null)return!1;for(const t of e.deps)if(Yt.has(t)||(t.f&de)!==0&&Po(t))return!0;return!1}function jr(e){var t=Nt;try{return Nt=!0,e()}finally{Nt=t}}function xl(e){H===null&&(q===null&&Lt(),It()),vn&&yt()}function kl(e,t){var n=t.last;n===null?t.last=t.first=e:(n.next=e,e.prev=n,t.last=e)}function Mt(e,t){var n=H;n!==null&&(n.f&et)!==0&&(e|=et);var r={ctx:We,deps:null,nodes:null,f:e|ye|Be,first:null,fn:t,last:null,next:null,parent:n,b:n&&n.b,prev:null,teardown:null,wv:0,ac:null};R==null||R.register_created_effect(r);var a=r;if((e&ht)!==0)cr!==null?cr.push(r):Tn.ensure().schedule(r);else if(t!==null){try{ur(r)}catch(l){throw Ge(r),l}a.deps===null&&a.teardown===null&&a.nodes===null&&a.first===a.last&&(a.f&an)===0&&(a=a.first,(e&Pe)!==0&&(e&Vt)!==0&&a!==null&&(a.f|=Vt))}if(a!==null&&(a.parent=n,n!==null&&kl(a,n),q!==null&&(q.f&de)!==0&&(e&Ie)===0)){var o=q;(o.effects??(o.effects=[])).push(a)}return r}function Za(){return q!==null&&!Nt}function ha(e){const t=Mt(Te,null);return Ae(t,ce),t.teardown=e,t}function ct(e){xl();var t=H.f,n=!q&&(t&fe)!==0&&We!==null&&!We.i;if(n){var r=We;(r.e??(r.e=[])).push(e)}else return Io(e)}function Io(e){return Mt(ht|xr,e)}function El(e){Tn.ensure();const t=Mt(Ie|an,e);return()=>{Ge(t)}}function Sl(e){Tn.ensure();const t=Mt(Ie|an,e);return(n={})=>new Promise(r=>{n.outro?Fr(t,()=>{Ge(t),r(void 0)}):(Ge(t),r(void 0))})}function Ja(e){return Mt(ht,e)}function Cl(e){return Mt(ln|an,e)}function va(e,t=0){return Mt(Te|t,e)}function Ze(e,t=[],n=[],r=[]){co(r,t,n,a=>{Mt(Te,()=>{e(...a.map(i))})})}function Dr(e,t=0){var n=Mt(Pe|t,e);return n}function Lo(e,t=0){var n=Mt($t|t,e);return n}function Jt(e){return Mt(fe|an,e)}function Oo(e){var t=e.teardown;if(t!==null){const n=vn,r=q;xo(!0),_t(null);try{t.call(null)}catch(a){Gt(a,e.parent)}finally{xo(n),_t(r)}}}function Xa(e,t=!1){var n=e.first;for(e.first=e.last=null;n!==null;){const a=n.ac;a!==null&&sr(()=>{a.abort(kn)});var r=n.next;(n.f&Ie)!==0?n.parent=null:Ge(n,t),n=r}}function Al(e){for(var t=e.first;t!==null;){var n=t.next;(t.f&fe)===0&&Ge(t),t=n}}function Ge(e,t=!0){var n=!1;(t||(e.f&Qn)!==0)&&e.nodes!==null&&e.nodes.end!==null&&(No(e.nodes.start,e.nodes.end),n=!0),e.f|=Rt,Xa(e,t&&!n),Mr(e,0);var r=e.nodes&&e.nodes.t;if(r!==null)for(const o of r)o.stop();Oo(e),e.f^=Rt,e.f|=Le;var a=e.parent;a!==null&&a.first!==null&&Mo(e),e.next=e.prev=e.teardown=e.ctx=e.deps=e.fn=e.nodes=e.ac=e.b=null}function No(e,t){for(;e!==null;){var n=e===t?null:qt(e);e.remove(),e=n}}function Mo(e){var t=e.parent,n=e.prev,r=e.next;n!==null&&(n.next=r),r!==null&&(r.prev=n),t!==null&&(t.first===e&&(t.first=r),t.last===e&&(t.last=n))}function Fr(e,t,n=!0){var r=[];e.f|=ze,jo(e,r,!0);var a=()=>{n&&Ge(e),t&&t()},o=r.length;if(o>0){var l=()=>--o||a();for(var s of r)s.out(l)}else a()}function jo(e,t,n){if((e.f&et)===0){e.f^=et;var r=e.nodes&&e.nodes.t;if(r!==null)for(const s of r)(s.is_global||n)&&t.push(s);for(var a=e.first;a!==null;){var o=a.next;if((a.f&Ie)===0){var l=(a.f&Vt)!==0||(a.f&fe)!==0&&(e.f&Pe)!==0;jo(a,t,l?n:!1)}a=o}}}function Do(e){e.f&=~ze,Fo(e,!0)}function Fo(e,t){if((e.f&ze)===0&&(e.f&et)!==0){e.f^=et,(e.f&ce)===0&&(Ae(e,ye),Tn.ensure().schedule(e));for(var n=e.first;n!==null;){var r=n.next,a=(n.f&Vt)!==0||(n.f&fe)!==0;Fo(n,a?t:!1),n=r}var o=e.nodes&&e.nodes.t;if(o!==null)for(const l of o)(l.is_global||t)&&l.in()}}function Uo(e,t){if(e.nodes)for(var n=e.nodes.start,r=e.nodes.end;n!==null;){var a=n===r?null:qt(n);t.append(n),n=a}}function Tl(e){let t=0,n=Lr(0),r;return()=>{Za()&&(i(n),va(()=>(t===0&&(r=jr(()=>e(()=>Or(n)))),t+=1,()=>{zt(()=>{t-=1,t===0&&(r==null||r(),r=void 0,Or(n))})})))}}function Ho(e){const t={get:n=>$r(t.store)[n],set:(n,r)=>{typeof n=="string"?Object.assign($r(t.store),{[n]:r}):Object.assign($r(t.store),n),t.store.set($r(t.store))},store:cl(e)};return t}globalThis.$altcha=globalThis.$altcha||{algorithms:new Map,defaults:Ho({}),i18n:Ho({}),instances:new Set,plugins:new Set};const $l={ariaLinkLabel:"Altcha (official website)",cancel:"Cancel",enterCode:"Enter code",enterCodeAria:"Enter code you hear. Press Space to play audio.",enterCodeFromImage:"To proceed, please enter the code from the image below.",error:"Verification failed. Try again later.",expired:"Verification expired. Try again.",footer:'Protected by <a href="https://altcha.org/" target="_blank" rel="noopener" aria-label="Altcha (official website, opens in new tab)">ALTCHA</a>',getAudioChallenge:"Get an audio challenge",label:"I'm not a robot",loading:"Loading...",reload:"Reload",verify:"Verify",verificationRequired:"Verification required!",verified:"Verified",verifying:"Verifying...",waitAlert:"Verifying... please wait."};globalThis.$altcha.i18n.set("en",$l);const Rl="5";typeof window<"u"&&((ys=window.__svelte??(window.__svelte={})).v??(ys.v=new Set)).add(Rl);const Kn=Symbol("events"),Vo=new Set,Qa=new Set;function zo(e,t,n,r={}){function a(o){if(r.capture||ni.call(t,o),!o.cancelBubble)return sr(()=>n==null?void 0:n.call(this,o))}return e.startsWith("pointer")||e.startsWith("touch")||e==="wheel"?zt(()=>{t.addEventListener(e,a,r)}):t.addEventListener(e,a,r),a}function je(e,t,n,r,a){var o={capture:r,passive:a},l=zo(e,t,n,o);(t===document.body||t===window||t===document||t instanceof HTMLMediaElement)&&ha(()=>{t.removeEventListener(e,l,o)})}function pa(e,t,n){(t[Kn]??(t[Kn]={}))[e]=n}function ga(e){for(var t=0;t<e.length;t++)Vo.add(e[t]);for(var n of Qa)n(e)}let ei=null,ti=!1;function ni(e){var w,V;var t=this,n=t.ownerDocument,r=e.type,a=((w=e.composedPath)==null?void 0:w.call(e))||[],o=a[0]||e.target;ei=e,ti||(ti=!0,setTimeout(()=>{ti=!1,ei=null}));var l=0,s=ei===e&&e[Kn];if(s){var f=a.indexOf(s);if(f!==-1&&(t===document||t===window)){e[Kn]=t;return}var u=a.indexOf(t);if(u===-1)return;f<=u&&(l=f)}if(o=a[l]||e.target,o!==t){A(e,"currentTarget",{configurable:!0,get(){return o||n}});var h=q,m=H;_t(null),Wt(null);try{for(var g,p=[];o!==null&&o!==t;){try{var b=(V=o[Kn])==null?void 0:V[r];b!=null&&(!o.disabled||e.target===o)&&b.call(o,e)}catch(M){g?p.push(M):g=M}if(e.cancelBubble)break;l++,o=l<a.length?a[l]:null}if(g){for(let M of p)queueMicrotask(()=>{throw M});throw g}}finally{e[Kn]=t,delete e.currentTarget,_t(h),Wt(m)}}}const ri=((_s=globalThis==null?void 0:globalThis.window)==null?void 0:_s.trustedTypes)&&globalThis.window.trustedTypes.createPolicy("svelte-trusted-html",{createHTML:e=>e});function Pl(e){return(ri==null?void 0:ri.createHTML(e))??e}function Bo(e){var t=Ua("template");return t.innerHTML=Pl(e.replaceAll("<!>","<!---->")),t.content}function pt(e,t){var n=H;n.nodes===null&&(n.nodes={start:e,end:t,a:null,t:null})}function Se(e,t){var n=(t&Js)!==0,r=(t&Xs)!==0,a,o=!e.startsWith("<!>");return()=>{if(U)return pt(z,null),z;a===void 0&&(a=Bo(o?e:"<!>"+e),n||(a=st(a)));var l=r||eo?document.importNode(a,!0):a.cloneNode(!0);if(n){var s=st(l),f=l.lastChild;pt(s,f)}else pt(l,l);return l}}function Il(e,t,n="svg"){var r=!e.startsWith("<!>"),a=`<${n}>${r?e:"<!>"+e}</${n}>`,o;return()=>{if(U)return pt(z,null),z;if(!o){var l=Bo(a),s=st(l);o=st(s)}var f=o.cloneNode(!0);return pt(f,f),f}}function ai(e,t){return Il(e,t,"svg")}function ma(e=""){if(!U){var t=Kt(e+"");return pt(t,t),t}var n=z;return n.nodeType!==Sn?(n.before(n=Kt()),tt(n)):sa(n),pt(n,n),n}function Ko(){if(U)return pt(z,null),z;var e=document.createDocumentFragment(),t=document.createComment(""),n=Kt();return e.append(t,n),pt(t,n),e}function W(e,t){if(U){var n=H;((n.f&Ht)===0||n.nodes.end===null)&&(n.nodes.end=z),Un();return}e!==null&&e.before(t)}function Ll(e){return e.endsWith("capture")&&e!=="gotpointercapture"&&e!=="lostpointercapture"}const Ol=["beforeinput","click","change","dblclick","contextmenu","focusin","focusout","input","keydown","keyup","mousedown","mousemove","mouseout","mouseover","mouseup","pointerdown","pointermove","pointerout","pointerover","pointerup","touchend","touchmove","touchstart"];function Nl(e){return Ol.includes(e)}const Ml={formnovalidate:"formNoValidate",ismap:"isMap",nomodule:"noModule",playsinline:"playsInline",readonly:"readOnly",defaultvalue:"defaultValue",defaultchecked:"defaultChecked",srcobject:"srcObject",novalidate:"noValidate",allowfullscreen:"allowFullscreen",disablepictureinpicture:"disablePictureInPicture",disableremoteplayback:"disableRemotePlayback"};function jl(e){return e=e.toLowerCase(),Ml[e]??e}const Dl=["touchstart","touchmove"];function Fl(e){return Dl.includes(e)}var Ul=Vt|an;function Hl(e,t,n,r){new Vl(e,t,n,r)}class Vl{constructor(t,n,r,a){j(this,se);N(this,"parent");N(this,"is_pending",!1);N(this,"transform_error");j(this,gt);j(this,zr,U?z:null);j(this,kt);j(this,Yn);j(this,rt);j(this,mt,null);j(this,at,null);j(this,bt,null);j(this,en,null);j(this,Wn,0);j(this,In,0);j(this,mr,!1);j(this,Br,new Set);j(this,Kr,new Set);j(this,mn,null);j(this,Ea,Tl(()=>(L(this,mn,Lr(d(this,Wn))),()=>{L(this,mn,null)})));var o;L(this,gt,t),L(this,kt,n),L(this,Yn,l=>{var s=H;s.b=this,s.f|=wt,r(l)}),this.parent=H.b,this.transform_error=a??((o=this.parent)==null?void 0:o.transform_error)??(l=>l),L(this,rt,Dr(()=>{if(U){const l=d(this,zr);Un();const s=l.data===Ki;if(l.data.startsWith(qi)){const u=JSON.parse(l.data.slice(qi.length));K(this,se,qs).call(this,u)}else s?K(this,se,Gs).call(this):K(this,se,Ks).call(this)}else K(this,se,Vi).call(this)},Ul)),U&&L(this,gt,z)}defer_effect(t){ao(t,d(this,Br),d(this,Kr))}is_rendered(){return!this.is_pending&&(!this.parent||this.parent.is_rendered())}has_pending_snippet(){return!!d(this,kt).pending}update_pending_count(t,n){K(this,se,zi).call(this,t,n),L(this,Wn,d(this,Wn)+t),!(!d(this,mn)||d(this,mr))&&(L(this,mr,!0),zt(()=>{L(this,mr,!1),d(this,mn)&&fa(d(this,mn),d(this,Wn))}))}get_effect_pending(){return d(this,Ea).call(this),i(d(this,mn))}error(t){if(!d(this,kt).onerror&&!d(this,kt).failed)throw t;R!=null&&R.is_fork?(d(this,mt)&&R.skip_effect(d(this,mt)),d(this,at)&&R.skip_effect(d(this,at)),d(this,bt)&&R.skip_effect(d(this,bt)),R.oncommit(()=>{K(this,se,Bi).call(this,t)})):K(this,se,Bi).call(this,t)}}gt=new WeakMap,zr=new WeakMap,kt=new WeakMap,Yn=new WeakMap,rt=new WeakMap,mt=new WeakMap,at=new WeakMap,bt=new WeakMap,en=new WeakMap,Wn=new WeakMap,In=new WeakMap,mr=new WeakMap,Br=new WeakMap,Kr=new WeakMap,mn=new WeakMap,Ea=new WeakMap,se=new WeakSet,Ks=function(){try{L(this,mt,Jt(()=>d(this,Yn).call(this,d(this,gt))))}catch(t){this.error(t)}},qs=function(t){const n=d(this,kt).failed,{reset:r,invoke_onerror:a}=K(this,se,Hi).call(this,t);zt(a),n&&L(this,bt,Jt(()=>{n(d(this,gt),()=>t,()=>r)}))},Hi=function(t){var n=!1,r=!1;const a=()=>{if(n){il();return}n=!0,r&&Ws(),d(this,bt)!==null&&Fr(d(this,bt),()=>{L(this,bt,null)}),K(this,se,Pa).call(this,()=>{K(this,se,Vi).call(this)})};return{reset:a,invoke_onerror:()=>{var l,s;try{r=!0,(s=(l=d(this,kt)).onerror)==null||s.call(l,t,a),r=!1}catch(f){Gt(f,d(this,rt)&&d(this,rt).parent)}}}},Gs=function(){const t=d(this,kt).pending;t&&(this.is_pending=!0,L(this,at,Jt(()=>t(d(this,gt)))),zt(()=>{var n=L(this,en,document.createDocumentFragment()),r=Kt(),a=!1;if(n.append(r),L(this,mt,K(this,se,Pa).call(this,()=>{try{return Jt(()=>d(this,Yn).call(this,r))}catch(o){try{this.error(o),a=!0}catch(l){Gt(l,d(this,rt).parent)}return null}})),d(this,mt)===null){L(this,en,null),a&&K(this,se,aa).call(this,R);return}d(this,In)===0&&(d(this,gt).before(n),L(this,en,null),Fr(d(this,at),()=>{L(this,at,null)}),K(this,se,aa).call(this,R))}))},Vi=function(){try{if(this.is_pending=this.has_pending_snippet(),L(this,In,0),L(this,Wn,0),L(this,mt,Jt(()=>{d(this,Yn).call(this,d(this,gt))})),d(this,In)>0){var t=L(this,en,document.createDocumentFragment());Uo(d(this,mt),t);const n=d(this,kt).pending;L(this,at,Jt(()=>n(d(this,gt))))}else K(this,se,aa).call(this,R)}catch(n){this.error(n)}},aa=function(t){this.is_pending=!1,t.transfer_effects(d(this,Br),d(this,Kr))},Pa=function(t){var n=H,r=q,a=We;Wt(d(this,rt)),_t(d(this,rt)),rr(d(this,rt).ctx);try{return Tn.ensure(),t()}finally{Wt(n),_t(r),rr(a)}},zi=function(t,n){var r;if(!this.has_pending_snippet()){this.parent&&K(r=this.parent,se,zi).call(r,t,n);return}L(this,In,d(this,In)+t),d(this,In)===0&&(K(this,se,aa).call(this,n),d(this,at)&&Fr(d(this,at),()=>{L(this,at,null)}),d(this,en)&&(d(this,gt).before(d(this,en)),L(this,en,null)))},Bi=function(t){d(this,mt)&&(Ge(d(this,mt)),L(this,mt,null)),d(this,at)&&(Ge(d(this,at)),L(this,at,null)),d(this,bt)&&(Ge(d(this,bt)),L(this,bt,null)),U&&(tt(d(this,zr)),Ma(),tt(ja()));let n=d(this,kt).failed;const r=a=>{const{reset:o,invoke_onerror:l}=K(this,se,Hi).call(this,a);l(),n&&L(this,bt,K(this,se,Pa).call(this,()=>{try{return Jt(()=>{var s=H;s.b=this,s.f|=wt,n(d(this,gt),()=>a,()=>o)})}catch(s){return Gt(s,d(this,rt).parent),null}}))};zt(()=>{var a;try{a=this.transform_error(t)}catch(o){Gt(o,d(this,rt)&&d(this,rt).parent);return}a!==null&&typeof a=="object"&&typeof a.then=="function"?a.then(r,o=>Gt(o,d(this,rt)&&d(this,rt).parent)):r(a)})};function Xt(e,t){var n=t==null?"":typeof t=="object"?`${t}`:t;n!==(e[_n]??(e[_n]=e.nodeValue))&&(e[_n]=n,e.nodeValue=`${n}`)}function qo(e,t){return Go(e,t)}function zl(e,t){Fa(),t.intro=t.intro??!1;const n=t.target,r=U,a=z;try{for(var o=st(n);o&&(o.nodeType!==Cn||o.data!==Oa);)o=qt(o);if(!o)throw Dn;Bt(!0),tt(o);const l=Go(e,{...t,anchor:o});return Bt(!1),l}catch(l){if(l instanceof Error&&l.message.split(`
`).some(s=>s.startsWith("https://svelte.dev/e/")))throw l;return l!==Dn&&console.warn("Failed to hydrate: ",l),t.recover===!1&&nr(),Fa(),ol(n),Bt(!1),qo(e,t)}finally{Bt(r),tt(a)}}const ba=new Map;function Go(e,{target:t,anchor:n,props:r={},events:a,context:o,intro:l=!0,transformError:s}){Fa();var f=void 0,u=Sl(()=>{var h=n??t.appendChild(Kt());Hl(h,{pending:()=>{}},p=>{fn({});var b=We;if(o&&(b.c=o),a&&(r.$$events=a),U&&pt(p,null),f=e(p,r)||Na(),U&&(H.nodes.end=z,z===null||z.nodeType!==Cn||z.data!==Gi))throw Tr(),Dn;dn()},s);var m=new Set,g=p=>{for(var b=0;b<p.length;b++){var w=p[b];if(!m.has(w)){m.add(w);var V=Fl(w);for(const Ce of[t,document]){var M=ba.get(Ce);M===void 0&&(M=new Map,ba.set(Ce,M));var X=M.get(w);X===void 0?(Ce.addEventListener(w,ni,{passive:V}),M.set(w,1)):M.set(w,X+1)}}}};return g($e(Vo)),Qa.add(g),()=>{var V;for(var p of m)for(const M of[t,document]){var b=ba.get(M),w=b.get(p);--w==0?(M.removeEventListener(p,ni),b.delete(p),b.size===0&&ba.delete(M)):b.set(p,w)}Qa.delete(g),h!==n&&((V=h.parentNode)==null||V.removeChild(h))}});return ii.set(f,u),f}let ii=new WeakMap;function Bl(e,t){const n=ii.get(e);return n?(ii.delete(e),n(t)):Promise.resolve()}class wa{constructor(t,n=!0){N(this,"anchor");j(this,Dt,new Map);j(this,bn,new Map);j(this,Ft,new Map);j(this,Zn,new Set);j(this,qr,!0);j(this,Sa,t=>{if(d(this,Dt).has(t)){var n=d(this,Dt).get(t),r=d(this,bn).get(n);if(r)Do(r),d(this,Zn).delete(n);else{var a=d(this,Ft).get(n);a&&(Do(a.effect),d(this,bn).set(n,a.effect),d(this,Ft).delete(n),a.fragment.lastChild.remove(),this.anchor.before(a.fragment),r=a.effect)}for(const[o,l]of d(this,Dt)){if(d(this,Dt).delete(o),o===t)break;const s=d(this,Ft).get(l);s&&(Ge(s.effect),d(this,Ft).delete(l))}for(const[o,l]of d(this,bn)){if(o===n||d(this,Zn).has(o))continue;const s=()=>{if(Array.from(d(this,Dt).values()).includes(o)){var u=document.createDocumentFragment();Uo(l,u),u.append(Kt()),d(this,Ft).set(o,{effect:l,fragment:u})}else Ge(l);d(this,Zn).delete(o),d(this,bn).delete(o)};d(this,qr)||!r?(d(this,Zn).add(o),Fr(l,s,!1)):s()}}});j(this,_i,t=>{d(this,Dt).delete(t);const n=Array.from(d(this,Dt).values());for(const[r,a]of d(this,Ft))n.includes(r)||(Ge(a.effect),d(this,Ft).delete(r))});this.anchor=t,L(this,qr,n)}ensure(t,n){var r=R;n&&!d(this,bn).has(t)&&!d(this,Ft).has(t)&&d(this,bn).set(t,Jt(()=>n(this.anchor))),d(this,Dt).set(r,t),U&&(this.anchor=z),d(this,Sa).call(this,r)}}Dt=new WeakMap,bn=new WeakMap,Ft=new WeakMap,Zn=new WeakMap,qr=new WeakMap,Sa=new WeakMap,_i=new WeakMap;function Kl(e,t,...n){var r=new wa(e);Dr(()=>{const a=t()??null;r.ensure(a,a&&(o=>a(o,...n)))},Vt)}function oi(e){We===null&&oa(),ct(()=>{const t=jr(e);if(typeof t=="function")return t})}function De(e,t,n=!1){var r;U&&(r=z,Un());var a=new wa(e),o=n?Vt:0;function l(s,f){if(U){var u=Ji(r);if(s!==parseInt(u.substring(1))){var h=ja();tt(h),a.anchor=h,Bt(!1),a.ensure(s,f),Bt(!0);return}}a.ensure(s,f)}Dr(()=>{var s=!1;t((f,u=0)=>{s=!0,l(u,f)}),s||l(-1,null)},o)}const ql=Symbol("NaN");function Gl(e,t,n){U&&Un();var r=new wa(e);Dr(()=>{var a=t();a!==a&&(a=ql),r.ensure(a,n)})}function Yo(e,t,n=!1,r=!1,a=!1,o=!1){var l=e,s="";if(n){var f=e;U&&(l=tt(st(f)))}Ze(()=>{var u=H;if(s===(s=t()??"")){U&&Un();return}if(n&&!U){u.nodes=null,f.innerHTML=s,s!==""&&pt(st(f),f.lastChild);return}if(u.nodes!==null&&(No(u.nodes.start,u.nodes.end),u.nodes=null),s!==""){if(U){z.data;for(var h=Un(),m=h;h!==null&&(h.nodeType!==Cn||h.data!=="");)m=h,h=qt(h);if(h===null)throw Tr(),Dn;pt(z,m),l=tt(h);return}var g=r?Qs:a?el:void 0,p=Ua(r?"svg":a?"math":"template",g);p.innerHTML=s;var b=r||a?p:p.content;if(pt(st(b),b.lastChild),r||a)for(;st(b);)l.before(st(b));else l.before(b)}})}function Yl(e,t,n){var r;U&&(r=z,Un());var a=new wa(e);Dr(()=>{var o=t()??null;if(U){var l=Ji(r),s=l===Oa,f=o!==null;if(s!==f){var u=ja();tt(u),a.anchor=u,Bt(!1),a.ensure(o,o&&(h=>n(h,o))),Bt(!0);return}}a.ensure(o,o&&(h=>n(h,o)))},Vt)}function Wl(e,t){var n=void 0,r;Lo(()=>{n!==(n=t())&&(r&&(Ge(r),r=null),n&&(r=Jt(()=>{Ja(()=>n(e))})))})}function Wo(e){var t,n,r="";if(typeof e=="string"||typeof e=="number")r+=e;else if(typeof e=="object")if(Array.isArray(e)){var a=e.length;for(t=0;t<a;t++)e[t]&&(n=Wo(e[t]))&&(r&&(r+=" "),r+=n)}else for(n in e)e[n]&&(r&&(r+=" "),r+=n);return r}function Zl(){for(var e,t,n=0,r="",a=arguments.length;n<a;n++)(e=arguments[n])&&(t=Wo(e))&&(r&&(r+=" "),r+=t);return r}function Jl(e){return typeof e=="object"?Zl(e):e??""}const Zo=[...` 	
\r\f \v\uFEFF`];function Xl(e,t,n){var r=e==null?"":""+e;if(n){for(var a of Object.keys(n))if(n[a])r=r?r+" "+a:a;else if(r.length)for(var o=a.length,l=0;(l=r.indexOf(a,l))>=0;){var s=l+o;(l===0||Zo.includes(r[l-1]))&&(s===r.length||Zo.includes(r[s]))?r=(l===0?"":r.substring(0,l))+r.substring(s+1):l=s}}return r===""?null:r}function Jo(e,t=!1){var n=t?" !important;":";",r="";for(var a of Object.keys(e)){var o=e[a];o!=null&&o!==""&&(r+=" "+a+": "+o+n)}return r}function si(e){return e[0]!=="-"||e[1]!=="-"?e.toLowerCase():e}function Ql(e,t){if(t){var n="",r,a;if(Array.isArray(t)?(r=t[0],a=t[1]):r=t,e){e=String(e).replaceAll(/\/\*.*?\*\//g,"").trim();var o=!1,l=0,s=!1,f=[];r&&f.push(...Object.keys(r).map(si)),a&&f.push(...Object.keys(a).map(si));var u=0,h=-1;const w=e.length;for(var m=0;m<w;m++){var g=e[m];if(s?g==="/"&&e[m-1]==="*"&&(s=!1):o?o===g&&(o=!1):g==="/"&&e[m+1]==="*"?s=!0:g==='"'||g==="'"?o=g:g==="("?l++:g===")"&&l--,!s&&o===!1&&l===0){if(g===":"&&h===-1)h=m;else if(g===";"||m===w-1){if(h!==-1){var p=si(e.substring(u,h).trim());if(!f.includes(p)){g!==";"&&m++;var b=e.substring(u,m).trim();n+=" "+b+";"}}u=m+1,h=-1}}}}return r&&(n+=Jo(r)),a&&(n+=Jo(a,!0)),n=n.trim(),n===""?null:n}return e==null?null:String(e)}function ec(e,t,n,r,a,o){var l=e[kr];if(U||l!==n||l===void 0){var s=Xl(n,r,o);(!U||s!==e.getAttribute("class"))&&(s==null?e.removeAttribute("class"):t?e.className=s:e.setAttribute("class",s)),e[kr]=n}else if(o&&a!==o)for(var f in o){var u=!!o[f];(a==null||u!==!!a[f])&&e.classList.toggle(f,u)}return o}function li(e,t={},n,r){for(var a in n){var o=n[a];t[a]!==o&&(n[a]==null?e.style.removeProperty(a):e.style.setProperty(a,o,r))}}function tc(e,t,n,r){var a=e[Er];if(U||a!==t){var o=Ql(t,r);(!U||o!==e.getAttribute("style"))&&(o==null?e.removeAttribute("style"):e.style.cssText=o),e[Er]=t}else r&&(Array.isArray(r)?(li(e,n==null?void 0:n[0],r[0]),li(e,n==null?void 0:n[1],r[1],"important")):li(e,n,r));return r}function Xo(e,t){t?e.hasAttribute("selected")||e.setAttribute("selected",""):e.removeAttribute("selected")}function Qo(e,t){var n=!("__defaultValue"in e);!n&&e.__defaultValue===t||(e.__defaultValue=t,es(e,!n||"__value"in e))}function es(e,t){var n=e.__defaultValue,r=e.multiple,a=r?n??[]:null;if(!(r&&!k(a))){var o=e.selectedIndex,l=t&&r?new Set(e.selectedOptions):null;for(var s of e.options){var f=ui(s);Xo(s,r?a.includes(f):Qi(f,n))}if(t)if(l!==null)for(s of e.options){var u=l.has(s);s.selected!==u&&(s.selected=u)}else e.selectedIndex!==o&&(e.selectedIndex=o)}}function ci(e,t,n=!1){if(e.multiple){if(t==null)return;if(!k(t))return al();for(var r of e.options)r.selected=t.includes(ui(r));return}for(r of e.options){var a=ui(r);if(Qi(a,t)){r.selected=!0;return}}(!n||t!==void 0)&&(e.selectedIndex=-1)}function nc(e){var t=new MutationObserver(n=>{n.every(rc)||("__defaultValue"in e&&es(e,!1),"__value"in e&&ci(e,e.__value))});t.observe(e,{childList:!0,subtree:!0,attributes:!0,attributeFilter:["value"]}),ha(()=>{t.disconnect()})}function ui(e){return"__value"in e?e.__value:e.value}function rc(e){if(e.target.closest("selectedcontent")!==null)return!0;if(e.type==="childList"){var t=[...e.addedNodes,...e.removedNodes];return t.length>0&&t.every(n=>n.nodeName==="SELECTEDCONTENT")}return!1}const Ur=Symbol("class"),Hr=Symbol("style"),ts=Symbol("is custom element"),ns=Symbol("is html"),ac=En?"link":"LINK",rs=En?"input":"INPUT",ic=En?"option":"OPTION",as=En?"select":"SELECT",oc=En?"progress":"PROGRESS";function fi(e){if(U){var t=!1,n=()=>{if(!t){if(t=!0,e.hasAttribute("value")){var r=e.value;Q(e,"value",null),e.value=r}if(e.hasAttribute("checked")){var a=e.checked;Q(e,"checked",null),e.checked=a}}};e[xn]=n,zt(n),lo()}}function sc(e,t){var n=di(e);n.value===(n.value=t??void 0)||e.value===t&&(t!==0||e.nodeName!==oc)||(e.value=t??"")}function Q(e,t,n,r){var a=di(e);U&&(a[t]=e.getAttribute(t),t==="src"||t==="srcset"||t==="href"&&e.nodeName===ac)||a[t]!==(a[t]=n)&&(t==="loading"&&(e[tr]=n),n==null?e.removeAttribute(t):typeof n!="string"&&os(e).has(t)?e[t]=n:e.setAttribute(t,n))}function lc(e,t,n,r,a=!1,o=!1){U&&a&&e.nodeName===rs&&("defaultValue"in n||"defaultChecked"in n||fi(e));var l=di(e),s=l[ts],f=!l[ns];let u=U&&s;u&&Bt(!1);var h=t||{},m=e.nodeName===ic,g=e.nodeName===as;for(var p in t)!(p in n)&&p[0]+p[1]!=="$$"&&(n[p]=null);n.class?n.class=Jl(n.class):n[Ur]&&(n.class=null),n[Hr]&&(n.style??(n.style=null));var b=os(e);if(e.nodeName===rs&&"type"in n&&("value"in n||"__value"in n)){var w=n.type;(w!==h.type||w===void 0&&e.hasAttribute("type"))&&(h.type=w,Q(e,"type",w))}for(const ee in n){let I=n[ee];if(m&&ee==="value"&&I==null){e.value=e.__value="",h[ee]=I;continue}if(ee==="class"){var V=e.namespaceURI==="http://www.w3.org/1999/xhtml";ec(e,V,I,r,t==null?void 0:t[Ur],n[Ur]),h[ee]=I,h[Ur]=n[Ur];continue}if(ee==="style"){tc(e,I,t==null?void 0:t[Hr],n[Hr]),h[ee]=I,h[Hr]=n[Hr];continue}var M=h[ee];if(!(I===M&&!(I===void 0&&e.hasAttribute(ee)))){h[ee]=I;var X=ee[0]+ee[1];if(X!=="$$")if(X==="on"){const be={},Xe="$$"+ee;let B=ee.slice(2);var Ce=Nl(B);if(Ll(B)&&(B=B.slice(0,-7),be.capture=!0),!Ce&&M){if(I!=null)continue;e.removeEventListener(B,h[Xe],be),h[Xe]=null}if(Ce)pa(B,e,I),ga([B]);else if(I!=null){let Fe=function(St){h[ee].call(this,St)};h[Xe]=zo(B,e,Fe,be)}}else if(ee==="style")Q(e,ee,I);else if(ee==="autofocus")fl(e,!!I);else if(!s&&(ee==="__value"||ee==="value"&&I!=null))e.value=e.__value=I;else if(ee==="selected"&&m)Xo(e,I);else{var Z=ee;f||(Z=jl(Z));var Je=Z==="defaultValue"||Z==="defaultChecked";if(g&&Z==="defaultValue")continue;if(I==null&&!s&&!Je)if(l[ee]=null,Z==="value"||Z==="checked"){let be=e;const Xe=t===void 0;if(Z==="value"){let B=be.defaultValue;be.removeAttribute(Z),be.defaultValue=B,be.value=be.__value=Xe?B:null}else{let B=be.defaultChecked;be.removeAttribute(Z),be.defaultChecked=B,be.checked=Xe?B:!1}}else e.removeAttribute(ee);else Je||(s||typeof I!="string")&&b.has(Z)?(e[Z]=I,Z in l&&(l[Z]=Oe)):typeof I!="function"&&Q(e,Z,I)}}}return u&&Bt(!0),h}function ya(e,t,n=[],r=[],a=[],o,l=!1,s=!1){co(a,n,r,f=>{var u=void 0,h={},m=e.nodeName===as,g=!1;if(Lo(()=>{var b=t(...f.map(i)),w=lc(e,u,b,o,l,s);if(g&&m){var V=e;"defaultValue"in b&&Qo(V,b.defaultValue),"value"in b&&ci(V,b.value)}for(let X of Object.getOwnPropertySymbols(h))b[X]||Ge(h[X]);for(let X of Object.getOwnPropertySymbols(b)){var M=b[X];X.description===tl&&(!u||M!==u[X])&&(h[X]&&Ge(h[X]),h[X]=Jt(()=>Wl(e,()=>M))),w[X]=M}u=w}),m){var p=e;Ja(()=>{var b=u;"defaultValue"in b&&Qo(p,b.defaultValue),ci(p,b.value,!0),nc(p)})}g=!0})}function di(e){return e[jn]??(e[jn]={[ts]:e.nodeName.includes("-"),[ns]:e.namespaceURI===Yi})}var is=new Map;function os(e){var t=e.getAttribute("is")||e.nodeName,n=is.get(t);if(n)return n;is.set(t,n=new Set);for(var r,a=e,o=Element.prototype;o!==a;){r=ue(a);for(var l in r)r[l].set&&l!=="innerHTML"&&l!=="textContent"&&l!=="innerText"&&n.add(l);a=ae(a)}return n}function cc(e,t,n=t){var r=new WeakSet;dl(e,"input",async a=>{var o=a?e.defaultValue:e.value;if(o=hi(e)?vi(o):o,n(o),R!==null&&r.add(R),await Bn(),o!==(o=t())){var l=e.selectionStart,s=e.selectionEnd,f=e.value.length;if(e.value=o??"",s!==null){var u=e.value.length;l===s&&s===f&&u>f?(e.selectionStart=u,e.selectionEnd=u):(e.selectionStart=l,e.selectionEnd=Math.min(s,u))}}}),(U&&e.defaultValue!==e.value||jr(t)==null&&e.value)&&(n(hi(e)?vi(e.value):e.value),R!==null&&r.add(R)),va(()=>{var a=t();if(e===document.activeElement){var o=R;if(r.has(o))return}hi(e)&&a===vi(e.value)||e.type==="date"&&!a&&!e.value||a!==e.value&&(e.value=a??"")})}function hi(e){var t=e.type;return t==="number"||t==="range"}function vi(e){return e===""?null:+e}function pi(e,t){return e===t||(e==null?void 0:e[cn])===t}function $n(e=Na(),t,n,r){var a=We.r,o=H;return Ja(()=>{var l,s;return va(()=>{l=s,s=[],jr(()=>{pi(n(...s),e)||(t(e,...s),l&&pi(n(...l),e)&&t(null,...l))})}),()=>{let f=o;for(;f!==a&&f.parent!==null&&f.parent.f&Rt;)f=f.parent;const u=()=>{s&&pi(n(...s),e)&&t(null,...s)},h=f.teardown;f.teardown=()=>{u(),h==null||h()}}}),e}const uc={get(e,t){if(!e.exclude.has(t))return e.props[t]},set(e,t){return!1},getOwnPropertyDescriptor(e,t){if(!e.exclude.has(t)&&t in e.props)return{enumerable:!0,configurable:!0,value:e.props[t]}},has(e,t){return e.exclude.has(t)?!1:t in e.props},ownKeys(e){return Reflect.ownKeys(e.props).filter(t=>!e.exclude.has(t))}};function _a(e,t,n){return new Proxy({props:e,exclude:t},uc)}function xe(e,t,n,r){var a=r,o=!0,l=()=>(o&&(o=!1,a=r),a),s;s=e[t],s===void 0&&r!==void 0&&(s=l());var f;f=()=>{var g=e[t];return g===void 0?l():(o=!0,g)};var u=!1,h=za(()=>(u=!1,f())),m=H;return(function(g,p){if(arguments.length>0){const b=p?i(h):g;return C(h,b),u=!0,a!==void 0&&(a=b),g}return vn&&u||(m.f&Le)!==0?h.v:i(h)})}function fc(e){return new dc(e)}class dc{constructor(t){j(this,wn);j(this,Et);var o;var n=new Map,r=(l,s)=>{var f=yo(s,!1,!1);return n.set(l,f),f};const a=new Proxy({...t.props||{},$$events:{}},{get(l,s){return i(n.get(s)??r(s,Reflect.get(l,s)))},has(l,s){return s===La?!0:(i(n.get(s)??r(s,Reflect.get(l,s))),Reflect.has(l,s))},set(l,s,f){return C(n.get(s)??r(s,f),f),Reflect.set(l,s,f)}});L(this,Et,(t.hydrate?zl:qo)(t.component,{target:t.target,anchor:t.anchor,props:a,context:t.context,intro:t.intro??!1,recover:t.recover,transformError:t.transformError})),(!((o=t==null?void 0:t.props)!=null&&o.$$host)||t.sync===!1)&&he(),L(this,wn,a.$$events);for(const l of Object.keys(d(this,Et)))l==="$set"||l==="$destroy"||l==="$on"||A(this,l,{get(){return d(this,Et)[l]},set(s){d(this,Et)[l]=s},enumerable:!0});d(this,Et).$set=l=>{Object.assign(a,l)},d(this,Et).$destroy=()=>{Bl(d(this,Et))}}$set(t){d(this,Et).$set(t)}$on(t,n){d(this,wn)[t]=d(this,wn)[t]||[];const r=(...a)=>n.call(this,...a);return d(this,wn)[t].push(r),()=>{d(this,wn)[t]=d(this,wn)[t].filter(a=>a!==r)}}$destroy(){d(this,Et).$destroy()}}wn=new WeakMap,Et=new WeakMap;let ss=class{};typeof HTMLElement=="function"&&(ss=class extends HTMLElement{constructor(t,n,r){super();N(this,"$$ctor");N(this,"$$s");N(this,"$$c");N(this,"$$cn",!1);N(this,"$$d",{});N(this,"$$r",!1);N(this,"$$p_d",{});N(this,"$$l",{});N(this,"$$l_u",new Map);N(this,"$$me");N(this,"$$shadowRoot",null);this.$$ctor=t,this.$$s=n,r&&(this.$$shadowRoot=this.attachShadow(r))}addEventListener(t,n,r){if(this.$$l[t]=this.$$l[t]||[],this.$$l[t].push(n),this.$$c){const a=this.$$c.$on(t,n);this.$$l_u.set(n,a)}super.addEventListener(t,n,r)}removeEventListener(t,n,r){if(super.removeEventListener(t,n,r),this.$$c){const a=this.$$l_u.get(n);a&&(a(),this.$$l_u.delete(n))}}async connectedCallback(){if(this.$$cn=!0,!this.$$c){let t=function(a){return o=>{const l=Ua("slot");a!=="default"&&(l.name=a),W(o,l)}};if(await Promise.resolve(),!this.$$cn||this.$$c)return;const n={},r=hc(this);for(const a of this.$$s)a in r&&(a==="default"&&!this.$$d.children?(this.$$d.children=t(a),n.default=!0):n[a]=t(a));for(const a of this.attributes){const o=this.$$g_p(a.name);o in this.$$d||(this.$$d[o]=xa(o,a.value,this.$$p_d,"toProp"))}for(const a in this.$$p_d)!(a in this.$$d)&&this[a]!==void 0&&(this.$$d[a]=this[a],delete this[a]);this.$$c=fc({component:this.$$ctor,target:this.$$shadowRoot||this,props:{...this.$$d,$$slots:n,$$host:this}}),this.$$me=El(()=>{va(()=>{var a;this.$$r=!0;for(const o of Me(this.$$c)){if(!((a=this.$$p_d[o])!=null&&a.reflect))continue;this.$$d[o]=this.$$c[o];const l=xa(o,this.$$d[o],this.$$p_d,"toAttribute");l==null?this.removeAttribute(this.$$p_d[o].attribute||o):this.setAttribute(this.$$p_d[o].attribute||o,l)}this.$$r=!1})});for(const a in this.$$l)for(const o of this.$$l[a]){const l=this.$$c.$on(a,o);this.$$l_u.set(o,l)}this.$$l={}}}attributeChangedCallback(t,n,r){var a;this.$$r||(t=this.$$g_p(t),this.$$d[t]=xa(t,r,this.$$p_d,"toProp"),(a=this.$$c)==null||a.$set({[t]:this.$$d[t]}))}disconnectedCallback(){this.$$cn=!1,Promise.resolve().then(()=>{!this.$$cn&&this.$$c&&(this.$$c.$destroy(),this.$$me(),this.$$c=void 0)})}$$g_p(t){return Me(this.$$p_d).find(n=>this.$$p_d[n].attribute===t||!this.$$p_d[n].attribute&&n.toLowerCase()===t)||t}});function xa(e,t,n,r){var o;const a=(o=n[e])==null?void 0:o.type;if(t=a==="Boolean"&&typeof t!="boolean"?t!=null:t,!r||!n[e])return t;if(r==="toAttribute")switch(a){case"Object":case"Array":return t==null?null:JSON.stringify(t);case"Boolean":return t?"":null;case"Number":return t??null;default:return t}else switch(a){case"Object":case"Array":return t&&JSON.parse(t);case"Boolean":return t;case"Number":return t!=null?+t:t;default:return t}}function hc(e){const t={};return e.childNodes.forEach(n=>{t[n.slot||"default"]=!0}),t}function Rn(e,t,n,r,a,o){let l=class extends ss{constructor(){super(e,n,a),this.$$p_d=t}static get observedAttributes(){return Me(t).map(s=>(t[s].attribute||s).toLowerCase())}};return Me(t).forEach(s=>{A(l.prototype,s,{get(){return this.$$c&&s in this.$$c?this.$$c[s]:this.$$d[s]},set(f){var m;f=xa(s,f,t),this.$$d[s]=f;var u=this.$$c;if(u){var h=(m=ge(u,s))==null?void 0:m.get;h?u[s]=f:u.$set({[s]:f})}}})}),r.forEach(s=>{A(l.prototype,s,{get(){var f;return(f=this.$$c)==null?void 0:f[s]}})}),e.element=l,l}var vc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),pc=Se('<div class="altcha-checkbox"><input/> <svg aria-hidden="true" width="12" height="9" viewBox="0 0 12 9"><polyline points="1 5 4 8 11 1"></polyline></svg> <div class="altcha-spinner altcha-checkbox-spinner" aria-hidden="true"></div></div>');function ls(e,t){fn(t,!0);let n=xe(t,"loading"),r=_a(t,vc),a;function o(){a==null||a.click()}var l={get loading(){return n()},set loading(h){n(h),he()}},s=pc(),f=He(s);ya(f,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),$n(f,h=>a=h,()=>a);var u=_e(f,2);return Ma(2),Ne(s),Ze(()=>Q(s,"data-loading",n())),pa("click",u,o),W(e,s),dn(l)}ga(["click"]),Rn(ls,{loading:{}},[],[],{mode:"open"});var gc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),mc=Se('<div class="altcha-checkbox-native"><input/> <div class="altcha-spinner altcha-checkbox-native-spinner"></div></div>');function cs(e,t){fn(t,!0);let n=xe(t,"loading"),r=_a(t,gc);var a={get loading(){return n()},set loading(s){n(s),he()}},o=mc(),l=He(o);return ya(l,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),Ma(2),Ne(o),Ze(()=>Q(o,"data-loading",n())),W(e,o),dn(a)}Rn(cs,{loading:{}},[],[],{mode:"open"});var bc=Se('<div><a target="_blank" rel="noopener" class="altcha-logo" aria-hidden="true" tabindex="-1"><svg width="22" height="22" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M2.33955 16.4279C5.88954 20.6586 12.1971 21.2105 16.4279 17.6604C18.4699 15.947 19.6548 13.5911 19.9352 11.1365L17.9886 10.4279C17.8738 12.5624 16.909 14.6459 15.1423 16.1284C11.7577 18.9684 6.71167 18.5269 3.87164 15.1423C1.03163 11.7577 1.4731 6.71166 4.8577 3.87164C8.24231 1.03162 13.2883 1.4731 16.1284 4.8577C16.9767 5.86872 17.5322 7.02798 17.804 8.2324L19.9522 9.01429C19.7622 7.07737 19.0059 5.17558 17.6604 3.57212C14.1104 -0.658624 7.80283 -1.21043 3.57212 2.33956C-0.658625 5.88958 -1.21046 12.1971 2.33955 16.4279Z" fill="currentColor"></path><path d="M3.57212 2.33956C1.65755 3.94607 0.496389 6.11731 0.12782 8.40523L2.04639 9.13961C2.26047 7.15832 3.21057 5.25375 4.8577 3.87164C8.24231 1.03162 13.2883 1.4731 16.1284 4.8577L13.8302 6.78606L19.9633 9.13364C19.7929 7.15555 19.0335 5.20847 17.6604 3.57212C14.1104 -0.658624 7.80283 -1.21043 3.57212 2.33956Z" fill="currentColor"></path><path d="M7 10H5C5 12.7614 7.23858 15 10 15C12.7614 15 15 12.7614 15 10H13C13 11.6569 11.6569 13 10 13C8.3431 13 7 11.6569 7 10Z" fill="currentColor"></path></svg></a></div>');function gi(e,t){fn(t,!0);let n=xe(t,"strings");const r="https://altcha.org";var a={get strings(){return n()},set strings(s){n(s),he()}},o=bc(),l=He(o);return Q(l,"href",r),Ne(o),Ze(()=>Q(l,"aria-label",n().ariaLinkLabel)),W(e,o),dn(a)}Rn(gi,{strings:{}},[],[],{mode:"open"});var wc=Se('<div class="altcha-footer"><p></p> <!></div>');function mi(e,t){fn(t,!0);let n=xe(t,"logo"),r=xe(t,"strings");var a={get logo(){return n()},set logo(u){n(u),he()},get strings(){return r()},set strings(u){r(u),he()}},o=wc(),l=He(o);Yo(l,()=>r().footer,!0),Ne(l);var s=_e(l,2);{var f=u=>{gi(u,{get strings(){return r()}})};De(s,u=>{n()&&u(f)})}return Ne(o),W(e,o),dn(a)}Rn(mi,{logo:{},strings:{}},[],[],{mode:"open"});var yc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),_c=Se('<div class="altcha-switch"><input/>  <div class="altcha-switch-toggle"><div class="altcha-spinner altcha-switch-spinner"></div></div></div>');function us(e,t){fn(t,!0);let n=xe(t,"loading"),r=_a(t,yc),a;function o(){a==null||a.click()}var l={get loading(){return n()},set loading(h){n(h),he()}},s=_c(),f=He(s);ya(f,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),$n(f,h=>a=h,()=>a);var u=_e(f,2);return Ne(s),Ze(()=>Q(s,"data-loading",n())),pa("click",u,o),W(e,s),dn(l)}ga(["click"]),Rn(us,{loading:{}},[],[],{mode:"open"});var Ye=(e=>(e.ERROR="error",e.LOADING="loading",e.PLAYING="playing",e.PAUSED="paused",e.READY="ready",e))(Ye||{}),fs=(e=>(e.SHA_256="SHA-256",e.SHA_384="SHA-384",e.SHA_512="SHA-512",e))(fs||{}),te=(e=>(e.CODE="code",e.ERROR="error",e.VERIFIED="verified",e.VERIFYING="verifying",e.UNVERIFIED="unverified",e.EXPIRED="expired",e))(te||{}),xc=Se('<div class="altcha-code-challenge-title"> </div>'),kc=Se('<div class="altcha-spinner"></div>'),Ec=ai('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M12.8659 3.00017L22.3922 19.5002C22.6684 19.9785 22.5045 20.5901 22.0262 20.8662C21.8742 20.954 21.7017 21.0002 21.5262 21.0002H2.47363C1.92135 21.0002 1.47363 20.5525 1.47363 20.0002C1.47363 19.8246 1.51984 19.6522 1.60761 19.5002L11.1339 3.00017C11.41 2.52187 12.0216 2.358 12.4999 2.63414C12.6519 2.72191 12.7782 2.84815 12.8659 3.00017ZM10.9999 16.0002V18.0002H12.9999V16.0002H10.9999ZM10.9999 9.00017V14.0002H12.9999V9.00017H10.9999Z"></path></svg>'),Sc=ai('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M15 7C15 6.44772 15.4477 6 16 6C16.5523 6 17 6.44772 17 7V17C17 17.5523 16.5523 18 16 18C15.4477 18 15 17.5523 15 17V7ZM7 7C7 6.44772 7.44772 6 8 6C8.55228 6 9 6.44772 9 7V17C9 17.5523 8.55228 18 8 18C7.44772 18 7 17.5523 7 17V7Z"></path></svg>'),Cc=ai('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M4 12H7C8.10457 12 9 12.8954 9 14V19C9 20.1046 8.10457 21 7 21H4C2.89543 21 2 20.1046 2 19V12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12V19C22 20.1046 21.1046 21 20 21H17C15.8954 21 15 20.1046 15 19V14C15 12.8954 15.8954 12 17 12H20C20 7.58172 16.4183 4 12 4C7.58172 4 4 7.58172 4 12Z"></path></svg>'),Ac=Se('<button type="button" class="altcha-button altcha-button-secondary"><!></button>'),Tc=Se('<audio hidden="" autoplay=""></audio>'),$c=Se('<div class="altcha-code-challenge"><form data-code-challenge="true"><!> <div class="altcha-code-challenge-text"> </div> <img class="altcha-code-challenge-image" alt=""/> <div class="altcha-code-challenge-row"><input type="text" class="altcha-input" autocomplete="off" name="" required=""/> <!> <button type="button" class="altcha-button altcha-button-secondary"><svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M2 12C2 17.5228 6.47715 22 12 22C17.5228 22 22 17.5228 22 12C22 6.47715 17.5228 2 12 2V4C16.4183 4 20 7.58172 20 12C20 16.4183 16.4183 20 12 20C7.58172 20 4 16.4183 4 12C4 9.25022 5.38734 6.82447 7.50024 5.38451L7.5 8H9.5V2L3.5 2V4L5.99918 3.99989C3.57075 5.82434 2 8.72873 2 12Z"></path></svg></button></div> <div class="altcha-code-challenge-buttons"><button type="submit" class="altcha-button"> </button> <button type="button" class="altcha-button altcha-button-secondary"> </button></div></form> <!></div>');function ds(e,t){fn(t,!0);let n=xe(t,"audioUrl"),r=xe(t,"codeChallenge"),a=xe(t,"config"),o=xe(t,"imageUrl"),l=xe(t,"onCancel"),s=xe(t,"onReload"),f=xe(t,"onSubmit"),u=xe(t,"strings"),h=G(void 0),m=G(void 0),g=G(void 0),p=G(!1),b=G(""),w=G(!1);oi(()=>(a().disableAutoFocus||Bn().then(()=>{var S;(S=i(g))==null||S.focus()}),()=>{i(m)&&(i(m).pause(),C(m,void 0))}));function V(){C(h,Ye.PAUSED,!0)}function M(S){C(h,Ye.ERROR,!0)}function X(){C(h,Ye.READY,!0)}function Ce(){C(h,Ye.LOADING,!0)}function Z(){C(h,Ye.PLAYING,!0)}function Je(){C(h,Ye.PAUSED,!0)}function ee(S){var ne;S.code==="Space"?(S.preventDefault(),S.stopPropagation(),Xe()):S.code==="Escape"&&(S.preventDefault(),S.stopPropagation(),(ne=l())==null||ne())}function I(S){var ne;S.preventDefault(),S.stopPropagation(),(ne=f())==null||ne(i(b))}function be(S){S.play().catch(ne=>{if(!(ne instanceof DOMException&&ne.name==="AbortError"))throw ne})}function Xe(){i(m)?i(h)===Ye.LOADING||(i(m).paused?(n()&&i(m).src!==n()&&(i(m).src=n()),i(m).currentTime=0,be(i(m))):i(m).pause()):(C(w,!0),requestAnimationFrame(()=>{i(m)&&n()&&(i(m).src=n(),be(i(m)))}))}var B={get audioUrl(){return n()},set audioUrl(S){n(S),he()},get codeChallenge(){return r()},set codeChallenge(S){r(S),he()},get config(){return a()},set config(S){a(S),he()},get imageUrl(){return o()},set imageUrl(S){o(S),he()},get onCancel(){return l()},set onCancel(S){l(S),he()},get onReload(){return s()},set onReload(S){s(S),he()},get onSubmit(){return f()},set onSubmit(S){f(S),he()},get strings(){return u()},set strings(S){u(S),he()}},Fe=$c(),St=He(Fe),ft=He(St);{var Ct=S=>{var ne=xc(),Xn=ir(ne,!0);Ze(()=>Xt(Xn,u().verificationRequired)),W(S,ne)};De(ft,S=>{a().codeChallengeDisplay!=="standard"&&S(Ct)})}var ke=_e(ft,2),yn=ir(ke,!0),T=_e(ke,2),Ve=_e(T,2),ve=He(Ve);fi(ve),ve.disabled=i(p),$n(ve,S=>C(g,S),()=>i(g));var _=_e(ve,2);{var Gr=S=>{var ne=Ac(),Xn=He(ne);{var Xr=it=>{var nn=kc();W(it,nn)},xi=it=>{var nn=Ec();W(it,nn)},ki=it=>{var nn=Sc();W(it,nn)},Ei=it=>{var nn=Cc();W(it,nn)};De(Xn,it=>{i(h)===Ye.LOADING?it(Xr):i(h)===Ye.ERROR?it(xi,1):i(h)===Ye.PLAYING?it(ki,2):it(Ei,-1)})}Ne(ne),Ze(()=>{Q(ne,"title",u().getAudioChallenge),ne.disabled=i(h)===Ye.LOADING||i(h)===Ye.ERROR,Q(ne,"aria-label",i(h)===Ye.LOADING?u().loading:u().getAudioChallenge)}),je("click",ne,()=>Xe(),!0),W(S,ne)};De(_,S=>{r().audio&&S(Gr)})}var Yr=_e(_,2);Ne(Ve);var tn=_e(Ve,2),Wr=He(tn),Ca=ir(Wr,!0),Jn=_e(Wr,2),Zr=ir(Jn,!0);Ne(tn),Ne(St);var Jr=_e(St,2);{var dt=S=>{var ne=Tc();$n(ne,Xn=>C(m,Xn),()=>i(m)),je("error",ne,M),je("loadstart",ne,Ce),je("canplay",ne,X),je("pause",ne,Je),je("playing",ne,Z),je("ended",ne,V),W(S,ne)};De(Jr,S=>{i(w)&&S(dt)})}return Ne(Fe),Ze(()=>{Xt(yn,u().enterCodeFromImage),Q(T,"src",o()),Q(ve,"minlength",r().length||1),Q(ve,"maxlength",r().length),Q(ve,"placeholder",u().enterCode),Q(ve,"aria-label",i(h)===Ye.LOADING?u().loading:i(h)===Ye.PLAYING?"":u().enterCodeAria),Q(ve,"aria-live",i(h)?"assertive":"polite"),Q(ve,"aria-busy",i(h)===Ye.LOADING),Q(Yr,"title",u().reload),Q(Yr,"aria-label",u().reload),Q(Wr,"aria-label",u().verify),Xt(Ca,u().verify),Q(Jn,"aria-label",u().cancel),Xt(Zr,u().cancel)}),je("submit",St,I,!0),pa("keydown",ve,ee),cc(ve,()=>i(b),S=>C(b,S)),je("click",Yr,()=>{var S;return(S=s())==null?void 0:S()},!0),je("click",Jn,()=>{var S;return(S=l())==null?void 0:S()},!0),W(e,Fe),dn(B)}ga(["keydown"]),Rn(ds,{audioUrl:{},codeChallenge:{},config:{},imageUrl:{},onCancel:{},onReload:{},onSubmit:{},strings:{}},[],[],{mode:"open"});var Rc=new Set(["$$slots","$$events","$$legacy","$$host","anchor","children","display","backdrop","onClickOutside","onClickOutsideDelay","onClose","placement","updateUISignal","variant"]),Pc=Se('<div class="altcha-popover-backdrop" data-backdrop=""></div>'),Ic=Se('<div class="altcha-popover-arrow"></div>'),Lc=Se('<div role="button" class="altcha-popover-close">&times;</div>'),Oc=Se('<!> <div><!> <!> <div class="altcha-popover-content"><!></div></div>',1);function bi(e,t){fn(t,!0);let n=xe(t,"anchor"),r=xe(t,"children"),a=xe(t,"display",7,"standard"),o=xe(t,"backdrop",7,!1),l=xe(t,"onClickOutside"),s=xe(t,"onClickOutsideDelay",7,600),f=xe(t,"onClose"),u=xe(t,"placement",7,"auto"),h=xe(t,"updateUISignal"),m=xe(t,"variant",7,"neutral"),g=_a(t,Rc),p=G(void 0),b=G(void 0),w=G(!1),V=G(0);ct(()=>{u()!=="auto"&&C(w,u()==="top")}),ct(()=>{h()&&Je()}),oi(()=>{const T=a()==="bottomsheet"||a()==="overlay";return T&&(i(b)&&document.body.append(i(b)),i(p)&&document.body.append(i(p))),Je(),Bn().then(()=>{C(V,Date.now(),!0)}),()=>{T&&(i(b)&&document.body.removeChild(i(b)),i(p)&&document.body.removeChild(i(p)))}});function M(){var T;(T=f())==null||T()}function X(T){var ve,_;const Ve=T.target;!((ve=i(p))!=null&&ve.contains(Ve))&&(!s()||i(V)+s()<Date.now())&&((_=l())==null||_())}function Ce(){Je()}function Z(){Je()}function Je(){if(n()&&u()==="auto"&&i(p)){const T=n().getBoundingClientRect(),ve=document.documentElement.clientHeight-(T.top+T.height)<i(p).clientHeight;i(w)!==ve&&C(w,ve)}}var ee={get anchor(){return n()},set anchor(T){n(T),he()},get children(){return r()},set children(T){r(T),he()},get display(){return a()},set display(T="standard"){a(T),he()},get backdrop(){return o()},set backdrop(T=!1){o(T),he()},get onClickOutside(){return l()},set onClickOutside(T){l(T),he()},get onClickOutsideDelay(){return s()},set onClickOutsideDelay(T=600){s(T),he()},get onClose(){return f()},set onClose(T){f(T),he()},get placement(){return u()},set placement(T="auto"){u(T),he()},get updateUISignal(){return h()},set updateUISignal(T){h(T),he()},get variant(){return m()},set variant(T="neutral"){m(T),he()}},I=Oc();je("click",Hn,X,!0),je("resize",Hn,Ce),je("scroll",Hn,Z);var be=ar(I);{var Xe=T=>{var Ve=Pc();$n(Ve,ve=>C(b,ve),()=>i(b)),W(T,Ve)};De(be,T=>{o()&&T(Xe)})}var B=_e(be,2);ya(B,()=>({...g,class:`altcha-popover ${(t.class||"")??""}`,"data-popover":!0,"data-variant":m(),"data-top":i(w),"data-display":a()}));var Fe=He(B);{var St=T=>{var Ve=Ic();W(T,Ve)};De(Fe,T=>{a()==="standard"&&T(St)})}var ft=_e(Fe,2);{var Ct=T=>{var Ve=Lc();je("click",Ve,M,!0),W(T,Ve)};De(ft,T=>{a()!=="standard"&&T(Ct)})}var ke=_e(ft,2),yn=He(ke);return Kl(yn,()=>r()??Re),Ne(ke),Ne(B),$n(B,T=>C(p,T),()=>i(p)),W(e,I),dn(ee)}Rn(bi,{anchor:{},children:{},display:{},backdrop:{},onClickOutside:{},onClickOutsideDelay:{},onClose:{},placement:{},updateUISignal:{},variant:{}},[],[],{mode:"open"});function Nc(e){return Array.from(new Uint8Array(e)).map(t=>t.toString(16).padStart(2,"0")).join("")}function Mc(e,t="altcha-css",n){var r,a;if(typeof document<"u"&&document&&!document.getElementById(t)){const o=document.createElement("style");o.id=t,o.textContent=e;const l=((r=document.currentScript)==null?void 0:r.nonce)??((a=document.querySelector('meta[name="csp-nonce"]'))==null?void 0:a.content);l&&(o.nonce=l),document.head.appendChild(o)}}Object.values(fs);async function hs(e){var g;const{challenge:t,concurrency:n=navigator.hardwareConcurrency,controller:r=new AbortController,createWorker:a,onOutOfMemory:o=p=>p>1?Math.floor(p/2):0,counterMode:l,timeout:s}=e,f=Math.min(16,Math.max(1,n)),u=[],h=()=>{for(const p of u)p.terminate()};for(let p=0;p<f;p++)u.push(await a(t.parameters.algorithm));let m=null;try{m=await Promise.race(u.map((p,b)=>(r.signal.addEventListener("abort",()=>{p.postMessage({type:"abort"})}),new Promise((w,V)=>{p.addEventListener("error",M=>{V(M)}),p.addEventListener("message",M=>{if(M.data){for(const X of u)X!==p&&X.postMessage({type:"abort"});if(M.data.error)return V(new Error(M.data.error))}w(M.data)}),p.postMessage({challenge:t,counterMode:l,counterStart:b,counterStep:f,timeout:s,type:"work"})}))))}catch(p){if(p instanceof Error&&!!((g=p==null?void 0:p.message)!=null&&g.includes("Out of memory"))&&o){h();const w=o(f);if(w)return hs({...e,challenge:t,controller:r,concurrency:w,createWorker:a})}throw p}finally{h()}return r.signal.aborted?null:m||null}class jc{constructor(t={}){N(this,"TAG_CODES",{INPUT:1,TEXTAREA:2,SELECT:3,BUTTON:4,A:5,DETAILS:6,SUMMARY:7,IFRAME:8,VIDEO:9,AUDIO:10});N(this,"maxSamples");N(this,"sampleInterval");N(this,"target");N(this,"focusStartTime",0);N(this,"focusInteraction",0);N(this,"focusInteractionTimer",null);N(this,"lastPointerSample",0);N(this,"lastTouchSample",0);N(this,"lastScrollSample",0);N(this,"pendingPointer",null);N(this,"pendingTouch",null);N(this,"focus",[]);N(this,"pointer",[]);N(this,"scroll",[]);N(this,"touch",[]);N(this,"onFocus",t=>{if(this.focusInteraction===2)return;const n=t.target;if(!(n instanceof Element))return;const r=performance.now();this.focusStartTime===0&&(this.focusStartTime=r),this.focus.push([Math.round(r-this.focusStartTime),n.tabIndex,this.TAG_CODES[n.tagName]??0,this.focusInteraction?1:0]),this.evict(this.focus)});N(this,"onInteraction",t=>{this.focusInteraction="keyCode"in t?1:2,this.focusInteractionTimer&&clearTimeout(this.focusInteractionTimer),this.focusInteractionTimer=setTimeout(()=>{this.focusInteraction=0},100)});N(this,"onPointer",t=>{if(t.pointerType==="touch")return;const n=t.timeStamp||performance.now();this.pendingPointer=[Math.round(t.clientX),Math.round(t.clientY),Math.round(n)],n-this.lastPointerSample>=this.sampleInterval&&(this.pointer.push(this.pendingPointer),this.lastPointerSample=n,this.pendingPointer=null,this.evict(this.pointer))});N(this,"onScroll",()=>{const t=performance.now();t-this.lastScrollSample<this.sampleInterval||(this.scroll.push([Math.round(window.scrollY),Math.round(t)]),this.lastScrollSample=t,this.evict(this.scroll))});N(this,"onTouchMove",t=>{const n=t.timeStamp||performance.now(),r=t.touches[0];r&&(this.pendingTouch=[Math.round(r.clientX),Math.round(r.clientY),Math.round(n),Math.round(r.force*1e3)/1e3,Math.round(r.radiusX||0),Math.round(r.radiusY||0)],n-this.lastTouchSample>=this.sampleInterval&&(this.touch.push(this.pendingTouch),this.lastTouchSample=n,this.pendingTouch=null,this.evict(this.touch)))});const{maxSamples:n=60,sampleInterval:r=50,target:a=window}=t;this.maxSamples=n,this.sampleInterval=r,this.target=a,this.attach()}destroy(){const t={capture:!0};this.target.removeEventListener("focusin",this.onFocus,t),this.target.removeEventListener("keydown",this.onInteraction,t),this.target.removeEventListener("pointerdown",this.onInteraction,t),this.target.removeEventListener("pointermove",this.onPointer,t),this.target.removeEventListener("scroll",this.onScroll,t),this.target.removeEventListener("touchmove",this.onTouchMove,t)}export(){return{focus:this.focus,maxTouchPoints:navigator.maxTouchPoints||0,pointer:this.pointer,scroll:this.scroll,time:Date.now(),touch:this.touch}}attach(){const t={passive:!0,capture:!0};this.target.addEventListener("focusin",this.onFocus,t),this.target.addEventListener("keydown",this.onInteraction,t),this.target.addEventListener("pointerdown",this.onInteraction,t),this.target.addEventListener("pointermove",this.onPointer,t),this.target.addEventListener("scroll",this.onScroll,t),this.target.addEventListener("touchmove",this.onTouchMove,t)}evict(t){t.length>this.maxSamples&&t.splice(0,t.length-this.maxSamples)}}var Dc=Se('<div class="altcha-overlay-backdrop" data-backdrop=""></div>'),Fc=Se('<div class="altcha-overlay-content"></div>'),Uc=Se('<div role="button" class="altcha-overlay-close">&times;</div> <!>',1),Hc=Se('<div class="altcha-floating-arrow"></div>'),Vc=Se('<input type="hidden"/>'),zc=Se('<div class="altcha-error">Secure context (HTTPS) required.</div>'),vs=Se('<div class="altcha-error"> </div>'),Bc=Se("<!> <!>",1),Kc=Se('<!> <div class="altcha"><!> <div class="altcha-main"><div><div class="altcha-checkbox-wrap"><!> <label><!></label></div> <!></div> <!> <!> <!></div> <!></div>',1);function qc(e,t){fn(t,!0);const n=()=>oo(h,"$altchaDefaults",a),r=()=>oo(b,"$altchaI18nStore",a),[a,o]=ul(),l='input[type="text"]:not([data-no-spamfilter]), textarea:not([data-no-spamfilter])',s='input[type="submit"], button[type="submit"], button:not([type="button"]):not([type="reset"])',f=["ar","fa","he","ur"],{isSecureContext:u}=globalThis,{store:h}=globalThis.$altcha.defaults,m=navigator.hardwareConcurrency||2,g=navigator.deviceMemory||0,p=g&&g<=4?Math.min(4,m):m,b=globalThis.$altcha.i18n.store,w=t.$$host,V=(c,v)=>{Bn().then(()=>{w==null||w.dispatchEvent(new CustomEvent(c,{detail:v}))})};let M=null,X=G(hn(new URL(location.origin))),Ce=G(!1),Z=G(null),Je=G(null),ee=G(null),I=G(hn(te.UNVERIFIED)),be=G(void 0),Xe=G(void 0),B=G(null),Fe=G(void 0),St=G(null),ft=G(null),Ct=G(null),ke=G(null),yn=G(hn([])),T=G(0),Ve=G(hn({})),ve=G(!0);const _=nt(()=>({fetch:(c,v)=>fetch(c,v),audioChallengeLanguage:"",auto:"off",barPlacement:"bottom",challenge:"",codeChallenge:null,codeChallengeDisplay:"standard",credentials:null,debug:!1,disableAutoFocus:!1,display:"standard",floatingAnchor:"",floatingOffset:8,floatingPersist:!1,floatingPlacement:"auto",hideFooter:!1,hideLogo:!1,humanInteractionSignature:!0,language:"",mockError:!1,minDuration:500,overlayContent:"",name:"altcha",popoverPlacement:"auto",retryOnOutOfMemoryError:!0,setCookie:null,serverVerificationFields:!1,serverVerificationTimeZone:!1,test:!1,timeout:9e4,type:"checkbox",validationMessage:"",verifyFunction:null,verifyUrl:"",workers:p,...n(),...i(Ve)})),Gr=nt(()=>`altcha-checkbox-${t.id||Math.floor(Math.random()*1e12).toString(16)}`),Yr=nt(()=>Wc(i(_).type)),tn=nt(()=>i(_).auto),Wr=nt(()=>i(I)===te.VERIFYING),Ca=nt(()=>!i(_).hideFooter),Jn=nt(()=>!i(_).hideLogo&&i(_).display!=="bar"),Zr=nt(()=>Zc(r(),[i(_).language,document.documentElement.lang,...navigator.languages])),Jr=nt(()=>f.includes(i(Zr).language)?"rtl":void 0),dt=nt(()=>({...i(Zr).strings})),S=nt(()=>{var c,v,x;return(v=(c=i(Z))==null?void 0:c.audio)!=null&&v.match(/^(https?:)?\//)?Aa(i(Z).audio,i(X),{language:i(_).audioChallengeLanguage||i(Zr).language}).toString():(x=i(Z))==null?void 0:x.audio}),ne=nt(()=>{var c,v,x;return(v=(c=i(Z))==null?void 0:c.image)!=null&&v.match(/^(https?:)?\//)?Aa(i(Z).image,i(X)):(x=i(Z))==null?void 0:x.image});ct(()=>{Qr({auto:t.auto,challenge:t.challenge,display:t.display,language:t.language,name:t.name,type:t.type,workers:t.workers})}),ct(()=>{t.theme?w==null||w.setAttribute("theme",t.theme):w==null||w.removeAttribute("theme")}),ct(()=>{if(t.configuration)try{Qr(JSON.parse(t.configuration))}catch{pe("unable to parse the `configuration` attribute (JSON expected)")}}),ct(()=>{i(ee)!==i(_).display&&Ta(i(_).display)}),ct(()=>{i(Ce)&&i(I)===te.VERIFYING&&C(Ce,!1)}),ct(()=>{!i(Ce)&&i(I)===te.VERIFIED&&C(Ce,!0)}),ct(()=>{if(!i(Ce)){const c=Si();c&&c.checked&&(c.checked=!1)}}),ct(()=>{var c;i(I)===te.VERIFIED&&((c=Si())==null||c.setCustomValidity(""))}),ct(()=>{if(i(tn)==="onload"){const c=setTimeout(()=>{br()},10);return()=>{c&&clearTimeout(c)}}}),ct(()=>{i(ft)&&pe("error:",i(ft))}),ct(()=>{i(ke)&&i(_).setCookie&&fu(i(ke),i(_).setCookie)}),oi(()=>{var c,v;return pe("mounted","3.5.0"),w&&globalThis.$altcha.instances.add(w),C(B,Xc(),!0),(c=i(B))==null||c.addEventListener("reset",Es),(v=i(B))==null||v.addEventListener("submit",Ss,{capture:!0}),document.addEventListener("focusin",ks),Xn(),i(_).humanInteractionSignature&&(pe("human interaction signature enabled"),M=new jc),V("load"),u||pe("secure context (HTTPS) required"),()=>{var x,y;xi(),w&&globalThis.$altcha.instances.delete(w),i(Ct)&&clearTimeout(i(Ct)),(x=i(B))==null||x.removeEventListener("reset",Es),(y=i(B))==null||y.removeEventListener("submit",Ss,{capture:!0}),document.removeEventListener("focusin",ks),M==null||M.destroy()}});function Xn(){C(yn,[...globalThis.$altcha.plugins].map(c=>new c(w)),!0),pe("activating plugins",i(yn).map(c=>c.constructor.name));for(const c of i(yn))c.activate()}async function Xr(c,...v){let x;for(const y of i(yn))x=await y[c].call(y,...v);return x}function xi(){for(const c of i(yn))c.destroy()}function ki(c){const[v,x]=c.salt.split("?"),y={};if(x)try{Object.assign(y,Object.fromEntries(new URLSearchParams(x).entries()))}catch{}const D={codeChallenge:c.codeChallenge,parameters:{algorithm:c.algorithm,cost:1,data:y,expiresAt:y!=null&&y.expires?parseInt(y.expires,10):void 0,keyLength:c.algorithm==="SHA-512"?64:c.algorithm==="SHA-384"?48:32,nonce:Nc(new TextEncoder().encode(c.salt)),keyPrefix:c.challenge,salt:""},signature:c.signature};return Object.defineProperties(D,{_originalSalt:{enumerable:!1,value:c.salt,writable:!1},_version:{enumerable:!1,value:1,writable:!1}}),D}function Ei(c,v){return{algorithm:c.parameters.algorithm,challenge:c.parameters.keyPrefix,number:v.counter,salt:"_originalSalt"in c?c._originalSalt:c.parameters.nonce,signature:c.signature,took:v.time||0}}async function it(c){await new Promise(v=>setTimeout(v,c))}async function nn(c=i(_).challenge,v){const x=await Xr("onFetchChallenge",c);let y=null;if(x!==void 0)return x;if(typeof c=="string")if(c.startsWith("{")){pe("parsing JSON challenge");try{y=JSON.parse(c)}catch{throw new Error("Unable to parse JSON challenge.")}}else{pe("fetching challenge from",(v==null?void 0:v.method)||"GET",c),C(X,new URL(c,location.origin),!0);const D=await i(_).fetch(c,{credentials:i(_).credentials||void 0,...v});await As(D);const O=D.headers.get("x-altcha-config");O&&lu(O);const ie=await D.json();if(ie&&"his"in ie&&ie.his){if(pe("requested HIS"),!M)throw new Error("Server requested HIS data but collector is disabled.");return nn(Aa(ie.his.url,i(X)),{body:JSON.stringify({his:M.export()}),headers:{"content-type":"application/json"},method:"POST"})}ie&&"hisResult"in ie&&ie.hisResult&&pe("HIS result",ie.hisResult),y=ie}else if(c&&typeof c=="object")try{y=JSON.parse(JSON.stringify(c))}catch{throw new Error("Unable to parse JSON challenge.")}if(Gc(y)&&(y=ki(y)),!Yc(y))throw new Error("Challenge validation failed.");return y}function Gc(c){return c!==null&&typeof c=="object"&&"challenge"in c}function Yc(c){return!!c&&typeof c=="object"&&"parameters"in c&&!!c.parameters&&typeof c.parameters=="object"&&"algorithm"in c.parameters&&"nonce"in c.parameters&&"salt"in c.parameters&&"keyPrefix"in c.parameters}function Si(){return document.getElementById(i(Gr))}function Wc(c){switch(c){case"checkbox":return ls;case"switch":return us;case"native":default:return cs}}function Zc(c,v){const x=Object.keys(c).map(D=>D.toLowerCase());let y=v.reduce((D,O)=>(O=O.toLowerCase(),D||(c[O]?O:null)||x.find(ie=>O.split("-")[0]===ie.split("-")[0])||null),null);return c[y||""]||(y="en"),{language:y,strings:c[y]}}function Jc(c){switch(c){case"bar":return i(_).barPlacement||"bottom";case"floating":return i(_).floatingPlacement||"auto";default:return}}function Xc(){var c,v;if(t.form){const x=w==null?void 0:w.getRootNode(),y=(c=x==null?void 0:x.getElementById)==null?void 0:c.call(x,t.form);return y instanceof HTMLFormElement?y:null}return((v=i(Fe))==null?void 0:v.closest("form"))??null}function xs(c){return i(B)?Array.from(i(B).elements).filter(v=>v.matches(c)):[]}function Qc(c){return xs(l).reduce((x,y)=>{const D=y.name,O=y.value;return D&&O&&(x[D]=/\n/.test(O)?O.replace(new RegExp("(?<!\\r)\\n","g"),`\r
`):O),x},{})}function eu(){try{return Intl.DateTimeFormat().resolvedOptions().timeZone}catch{}}function Aa(c,v,x){const y=new URL(c,v);if(y.search||(y.search=v.search),x)for(const D in x)x[D]!==void 0&&x[D]!==null&&y.searchParams.set(D,x[D]);return y.toString()}function tu(c){!i(Ce)&&c.currentTarget.checked?(c.preventDefault(),c.currentTarget.checked=!1,i(I)!==te.VERIFYING&&br()):c.currentTarget.checked||(c.preventDefault(),At())}function nu(c){i(I)===te.VERIFYING?c.currentTarget.setCustomValidity(i(dt).waitAlert):i(_).validationMessage&&c.currentTarget.setCustomValidity(i(_).validationMessage)}function ru(){Ta(i(_).display),At()}function au(){$a()}function iu(c){const v=c.target;i(_).display==="floating"&&v&&!(w!=null&&w.contains(v))&&!v.hasAttribute("data-backdrop")&&!v.closest("[data-popover]")&&i(I)!==te.VERIFIED&&!i(_).floatingPersist&&Ci()}function ks(c){const v=c.target;i(tn)==="onfocus"&&i(I)===te.UNVERIFIED&&i(B)&&v instanceof Element&&(i(B).contains(v)||v.form===i(B))&&br()}function Es(){Ta(i(_).display),At()}function Ss(c){const v=c.target;(v==null?void 0:v.getAttribute("data-code-challenge"))!=="true"&&i(tn)==="onsubmit"&&i(I)===te.UNVERIFIED&&(c.preventDefault(),c.stopPropagation(),C(St,c.submitter,!0),Ai(),br().then(x=>{x&&!i(Z)&&Bn().then(()=>{Cs(i(St))})}))}function ou(c){c.persisted&&(Ta(i(_).display),At())}function su(){$a()}function lu(c){var v,x;try{const y=JSON.parse(c);y&&typeof y=="object"&&Qr({serverVerificationFields:(v=y==null?void 0:y.sentinel)==null?void 0:v.fields,serverVerificationTimeZone:(x=y==null?void 0:y.sentinel)==null?void 0:x.timeZone,verifyUrl:y.verifyurl,...y})}catch(y){pe("unable to configure from x-altcha-config header",y)}}function cu(c=20){if(!i(Fe))return;const v=i(_).floatingPlacement;if(!i(Xe)&&(C(Xe,(i(_).floatingAnchor instanceof HTMLElement?i(_).floatingAnchor:i(_).floatingAnchor?document.querySelector(i(_).floatingAnchor):xs(s)[0])||i(B),!0),!i(Xe))){pe("unable to find floating anchor element");return}const x=parseInt(i(_).floatingOffset,10)||12,y=i(Xe).getBoundingClientRect(),D=i(Fe).getBoundingClientRect(),O=document.documentElement.clientHeight,ie=document.documentElement.clientWidth,Qe=!v||v==="auto"?y.bottom+D.height+x+c>O:v==="top",we=Math.max(c,Math.min(ie-c-D.width,y.left+y.width/2-D.width/2));if(i(Fe).style.setProperty("--altcha-floating-left",`${we}px`),i(Fe).style.setProperty("--altcha-floating-top",Qe?`${y.top-(D.height+x)}px`:`${y.bottom+x}px`),i(Fe).setAttribute("data-floating-position",Qe?"top":"bottom"),i(be)){const ot=i(be).getBoundingClientRect();i(be).style.left=y.left-we+y.width/2-ot.width/2+"px"}}async function uu(c,v){const x=await Xr("onRequestServerVerification",c,v);if(x!==void 0)return x;if(pe("requesting server verification from",i(_).verifyUrl),!i(_).verifyUrl)throw new Error("Parameter verifyUrl must be set for server verification.");const y=await i(_).fetch(Aa(i(_).verifyUrl,i(X)),{body:JSON.stringify({code:v,fields:i(_).serverVerificationFields?Qc():void 0,payload:c,timeZone:i(_).serverVerificationTimeZone?eu():void 0}),credentials:i(_).credentials||void 0,headers:{"Content-Type":"application/json"},method:"POST"});await As(y);const D=await y.json();return D&&typeof D=="object"&&"payload"in D&&D.payload&&V("serververification",D),D}function Cs(c){var v;i(B)&&"requestSubmit"in i(B)?i(B).requestSubmit(c):(v=i(B))!=null&&v.reportValidity()&&(c?c.click():i(B).submit())}function fu(c,v={}){const{domain:x,name:y=i(_).name,maxAge:D,path:O,sameSite:ie,secure:Qe}=v;let we=`${encodeURIComponent(y)}=${encodeURIComponent(c)}`;x&&(we+=`; Domain=${x}`),D!=null&&(we+=`; Max-Age=${D}`),O&&(we+=`; Path=${O}`),ie&&(we+=`; SameSite=${ie}`),Qe&&(we+="; Secure"),document.cookie=we}function Ta(c){switch(c){case"bar":case"floating":case"overlay":Ci(),(!i(tn)||i(tn)==="off")&&(i(Ve).auto="onsubmit");break;case"standard":Ai()}i(ee)!==c&&C(ee,c,!0)}function du(c){i(Ct)&&clearTimeout(i(Ct));const v=()=>{i(I)!==te.UNVERIFIED?(C(Ce,!1),Tt(te.EXPIRED)):At(),V("expired")},x=c*1e3-Date.now();x>=1?C(Ct,setTimeout(v,x),!0):v()}async function As(c){var x;if(c.status>=400){if((x=c.headers.get("content-type"))!=null&&x.includes("/json")){let y;try{y=await c.json()}catch{}if(y&&"error"in y)throw new Error(`Server responded with ${c.status} - ${y.error}`)}throw new Error(`Server responded with ${c.status}.`)}const v=c.headers.get("content-type");if(!v||!v.includes("/json"))throw new Error(`Server responded with invalid content-type. Expected application/json, received ${v}.`)}async function Ts(c){var x;if(!i(ke)){Tt(te.ERROR,"Cannot verify code challenge without PoW payload.");return}Tt(te.VERIFYING);let v=null;if(i(_).verifyUrl)v=await uu(i(ke),c);else if(i(_).verifyFunction)v=await i(_).verifyFunction(i(ke),c);else{Tt(te.ERROR,"Parameter verifyUrl is required for code challenge verification.");return}v!=null&&v.payload&&(C(ke,v.payload,!0),pe("server payload",i(ke))),(v==null?void 0:v.verified)===!0?(pe("verified"),Tt(te.VERIFIED),V("verified",{payload:i(ke)}),i(tn)==="onsubmit"&&Bn().then(()=>{Cs(i(St))})):Tt(te.ERROR,(v==null?void 0:v.reason)||"Verification failed."),i(_).disableAutoFocus||(x=Si())==null||x.focus()}function Qr(c){Object.assign(i(Ve),{...Object.fromEntries(Object.entries(c).filter(([v,x])=>x!==void 0))})}function hu(){return{...i(_)}}function vu(){return i(I)}function Ci(){C(ve,!1)}function pe(...c){(i(_).debug||c.some(v=>v instanceof Error))&&console[c[0]instanceof Error?"error":"log"]("ALTCHA",`[name=${i(_).name}]`,...c)}function At(c=te.UNVERIFIED,v=null){C(Ce,!1),C(ft,v,!0),C(ke,null),i(Je)&&i(Je).abort(),i(Ct)&&(clearTimeout(i(Ct)),C(Ct,null)),Tt(c)}function Tt(c,v=null){C(I,c,!0),C(ft,v,!0),V("statechange",{payload:i(ke),state:i(I)})}function Ai(){C(ve,!0),Bn().then(()=>{$a()})}function $a(){switch(i(_).display){case"floating":return cu()}C(T,i(T)+1)}async function br(c={}){var ot,Ln;const{concurrency:v=Math.max(1,i(_).workers),controller:x=new AbortController,minDuration:y=i(_).minDuration}=c,D=performance.now();let O=null,ie=null,Qe=!1;const we=await Xr("onVerify",c);if(we!==void 0)return we;At(te.VERIFYING),C(Je,x,!0);try{if(!u)throw new Error("Secure context (HTTPS) required.");if(i(_).mockError)throw new Error("Mock error.");if(i(_).test)return pe("running test mode with null challenge"),await it(Math.max(0,y-(performance.now()-D))),(ot=i(Je))!=null&&ot.signal.aborted?(At(),null):(C(ke,btoa(JSON.stringify({challenge:null,solution:null,test:!0})),!0),pe("verified"),Tt(te.VERIFIED),V("verified",{payload:i(ke)}),{payload:i(ke)});if(O=await nn(),!O)throw new Error("Failed to fetch challenge.");pe("challenge",O),"configuration"in O&&(pe("re-configuring from challenge",O.configuration),Qr(O.configuration)),O.parameters.expiresAt&&du(O.parameters.expiresAt),Qe="_version"in O&&O._version===1;const Ut=globalThis.$altcha.algorithms.get(O.parameters.algorithm);if(!Ut)throw new Error(`Unsupported algorithm ${O.parameters.algorithm}.`);if(ie=await hs({challenge:O,concurrency:v,controller:x,createWorker:Ut,counterMode:Qe?"string":"uint32",onOutOfMemory:Ns=>{if(pe("out of memory error received"),V("outofmemory"),i(_).retryOnOutOfMemoryError&&Ns>1){const Ms=Math.floor(Ns/2);return pe(`retrying with ${Ms} workers...`),Ms}},timeout:i(_).timeout}),(Ln=i(Je))!=null&&Ln.signal.aborted)return At(),null;if(!ie)throw new Error("Failed to find solution.");pe("solution",ie),await it(Math.max(0,y-(performance.now()-D))),C(Z,O.codeChallenge||i(_).codeChallenge||null,!0),Qe?C(ke,btoa(JSON.stringify(Ei(O,ie))),!0):C(ke,btoa(JSON.stringify({challenge:{parameters:O.parameters,signature:O.signature},solution:ie})),!0),i(Z)?(pe("requesting code verification"),Tt(te.CODE),V("codechallenge",{codeChallenge:i(Z)})):i(_).verifyUrl?await Ts():(pe("verified"),Tt(te.VERIFIED),V("verified",{payload:i(ke)}))}catch(Ut){return pe("verification failed",Ut),Tt(te.ERROR,String(Ut)),null}finally{C(Je,null)}return{challenge:O,payload:i(ke),solution:ie}}var pu={configure:Qr,getConfiguration:hu,getState:vu,hide:Ci,log:pe,reset:At,setState:Tt,show:Ai,updateUI:$a,verify:br},$s=Kc();je("scroll",Da,au),je("click",Da,iu),je("pageshow",Hn,ou),je("resize",Hn,su);var Rs=ar($s);{var gu=c=>{var v=Dc();W(c,v)};De(Rs,c=>{i(_).display==="overlay"&&i(ve)&&c(gu)})}var rn=_e(Rs,2),Ps=He(rn);{var mu=c=>{var v=Uc(),x=ar(v),y=_e(x,2);{var D=O=>{var ie=Fc();Yo(ie,()=>{var Qe;return(Qe=document.querySelector(i(_).overlayContent))==null?void 0:Qe.innerHTML},!0),Ne(ie),W(O,ie)};De(y,O=>{i(_).overlayContent&&O(D)})}je("click",x,ru,!0),W(c,v)};De(Ps,c=>{i(_).display==="overlay"&&i(ve)&&c(mu)})}var Ti=_e(Ps,2),$i=He(Ti),Ri=He($i),Is=He(Ri);{let c=nt(()=>i(_).display==="standard"&&i(tn)!=="onsubmit"||i(I)===te.VERIFYING);Yl(Is,()=>i(Yr),(v,x)=>{x(v,{get id(){return i(Gr)},get form(){return t.form},name:"",get required(){return i(c)},get loading(){return i(Wr)},get checked(){return i(Ce)},onchange:tu,oninvalid:nu})})}var Pi=_e(Is,2),bu=He(Pi);{var wu=c=>{var v=ma();Ze(()=>Xt(v,i(dt).verificationRequired)),W(c,v)},yu=c=>{var v=ma();Ze(()=>Xt(v,i(dt).verifying)),W(c,v)},_u=c=>{var v=ma();Ze(()=>Xt(v,i(dt).verified)),W(c,v)},xu=c=>{var v=ma();Ze(()=>Xt(v,i(dt).label)),W(c,v)};De(bu,c=>{i(I)===te.CODE&&i(Z)?c(wu):i(I)===te.VERIFYING?c(yu,1):i(I)===te.VERIFIED?c(_u,2):c(xu,-1)})}Ne(Pi),Ne(Ri);var ku=_e(Ri,2);{var Eu=c=>{gi(c,{get strings(){return i(dt)}})};De(ku,c=>{i(Jn)&&c(Eu)})}Ne($i);var Ls=_e($i,2);{var Su=c=>{{let v=nt(()=>i(_).display==="bar"&&i(Jn));mi(c,{get logo(){return i(v)},get strings(){return i(dt)}})}};De(Ls,c=>{i(Ca)&&c(Su)})}var Os=_e(Ls,2);{var Cu=c=>{var v=Hc();$n(v,x=>C(be,x),()=>i(be)),W(c,v)};De(Os,c=>{i(_).display==="floating"&&c(Cu)})}var Au=_e(Os,2);{var Tu=c=>{var v=Vc();fi(v),Ze(()=>{Q(v,"form",t.form),Q(v,"name",i(_).name),sc(v,i(ke))}),W(c,v)};De(Au,c=>{i(_).setCookie||c(Tu)})}Ne(Ti);var $u=_e(Ti,2);{var Ru=c=>{bi(c,{get anchor(){return i(Fe)},onClickOutside:()=>{u&&At()},get placement(){return i(_).popoverPlacement},role:"alert",variant:"error",get dir(){return i(Jr)},get updateUISignal(){return i(T)},children:(v,x)=>{var y=Ko(),D=ar(y);{var O=we=>{var ot=zc();W(we,ot)},ie=we=>{var ot=vs(),Ln=ir(ot,!0);Ze(()=>Xt(Ln,i(dt).expired)),W(we,ot)},Qe=we=>{var ot=vs(),Ln=ir(ot,!0);Ze(()=>{Q(ot,"title",i(ft)),Xt(Ln,i(dt).error)}),W(we,ot)};De(D,we=>{!i(ft)&&!u?we(O):!i(ft)&&i(I)===te.EXPIRED?we(ie,1):we(Qe,-1)})}W(v,y)},$$slots:{default:!0}})},Pu=c=>{var v=Ko(),x=ar(v);Gl(x,()=>i(Z),y=>{{let D=nt(()=>i(_).codeChallengeDisplay!=="standard");bi(y,{get anchor(){return i(Fe)},get backdrop(){return i(D)},get display(){return i(_).codeChallengeDisplay},onClose:()=>{At()},get placement(){return i(_).popoverPlacement},role:"dialog",get"aria-label"(){return i(dt).verificationRequired},get dir(){return i(Jr)},get updateUISignal(){return i(T)},children:(O,ie)=>{var Qe=Bc(),we=ar(Qe);ds(we,{get audioUrl(){return i(S)},get imageUrl(){return i(ne)},onCancel:()=>At(),onReload:()=>br(),onSubmit:Ut=>Ts(Ut),get codeChallenge(){return i(Z)},get config(){return i(_)},get strings(){return i(dt)}});var ot=_e(we,2);{var Ln=Ut=>{mi(Ut,{get logo(){return i(Jn)},get strings(){return i(dt)}})};De(ot,Ut=>{i(Ca)&&i(_).codeChallengeDisplay!=="standard"&&Ut(Ln)})}W(O,Qe)},$$slots:{default:!0}})}}),W(c,v)};De($u,c=>{i(ft)||i(I)===te.EXPIRED||!u?c(Ru):i(Z)&&i(I)===te.CODE&&c(Pu,1)})}Ne(rn),$n(rn,c=>C(Fe,c),()=>i(Fe)),Ze(c=>{Q(rn,"data-state",i(I)),Q(rn,"data-display",i(_).display||void 0),Q(rn,"data-placement",c),Q(rn,"data-visible",i(ve)||void 0),Q(rn,"dir",i(Jr)),Q(Pi,"for",i(Gr)),rn.dir=rn.dir},[()=>Jc(i(_).display)]),W(e,$s);var Iu=dn(pu);return o(),Iu}typeof window<"u"&&window.customElements&&!customElements.get("altcha-widget")&&customElements.define("altcha-widget",Rn(qc,{auto:{type:"String"},challenge:{type:"String"},configuration:{type:"String"},display:{type:"String"},form:{type:"String"},language:{type:"String"},name:{type:"String"},theme:{type:"String"},type:{type:"String"},workers:{type:"Number"}},[],["configure","getConfiguration","getState","hide","log","reset","setState","show","updateUI","verify"]));const ps=`(function() {
  "use strict";
  function assertAlgorithm(algorithm, allowed) {
    if (!allowed.includes(algorithm)) {
      throw new Error(
        \`Unsupported algorithm: \${String(algorithm)}. Expected one of: \${allowed.join(", ")}.\`
      );
    }
  }
  function bufferStartsWith(buffer, prefix) {
    if (prefix.length > buffer.length) {
      return false;
    }
    for (let i = 0; i < prefix.length; i++) {
      if (buffer[i] !== prefix[i]) {
        return false;
      }
    }
    return true;
  }
  function bufferToHex(buffer) {
    return Array.from(new Uint8Array(buffer)).map((b) => b.toString(16).padStart(2, "0")).join("");
  }
  function concatBuffers(a, b) {
    const out = new Uint8Array(a.length + b.length);
    out.set(a, 0);
    out.set(b, a.length);
    return out;
  }
  function hexToBuffer(hex) {
    if (hex.length % 2 !== 0) {
      throw new Error(\`Hex string must have an even length. Got: \${hex}\`);
    }
    if (!/^[0-9a-fA-F]*$/.test(hex)) {
      throw new Error("Hex string contains non-hex characters.");
    }
    const buffer = new Uint8Array(hex.length / 2);
    for (let i = 0; i < buffer.length; i++) {
      buffer[i] = parseInt(hex.substring(i * 2, i * 2 + 2), 16);
    }
    return buffer;
  }
  async function delay(ms) {
    await new Promise((resolve) => setTimeout(resolve, ms));
  }
  function timeDuration(start) {
    return Math.floor((performance.now() - start) * 10) / 10;
  }
  var HmacAlgorithm = /* @__PURE__ */ ((HmacAlgorithm2) => {
    HmacAlgorithm2["SHA_256"] = "SHA-256";
    HmacAlgorithm2["SHA_384"] = "SHA-384";
    HmacAlgorithm2["SHA_512"] = "SHA-512";
    return HmacAlgorithm2;
  })(HmacAlgorithm || {});
  Object.values(HmacAlgorithm);
  const MAX_COUNTER = {
    string: Number.MAX_SAFE_INTEGER,
    uint32: 4294967295
  };
  function isValidCounter(n, mode) {
    return Number.isInteger(n) && n >= 0 && n <= MAX_COUNTER[mode];
  }
  class PasswordBuffer {
    constructor(nonce, mode = "uint32") {
      this.nonce = nonce;
      this.mode = mode;
      this.buffer = new Uint8Array(this.nonce.length + this.COUNTER_BYTES);
      this.buffer.set(this.nonce, 0);
      this.dataView = new DataView(this.buffer.buffer);
    }
    nonce;
    mode;
    COUNTER_BYTES = 4;
    buffer;
    dataView;
    encoder = new TextEncoder();
    /**
     * Appends the counter to the nonce buffer.
     * In 'string' mode, encodes the counter as a UTF-8 string.
     * In 'uint32' mode, writes the counter as a big-endian 32-bit integer.
     * Throws a RangeError unless the counter is an integer the mode encodes exactly.
     */
    setCounter(n) {
      if (!isValidCounter(n, this.mode)) {
        throw new RangeError(
          \`counter must be an integer from 0 to \${MAX_COUNTER[this.mode]}. Got: \${n}\`
        );
      }
      if (this.mode === "string") {
        return concatBuffers(this.nonce, this.encoder.encode(n.toString()));
      }
      this.dataView.setUint32(this.nonce.length, n, false);
      return this.buffer;
    }
  }
  function assertKeyPrefix(keyPrefix, keyLength) {
    if (typeof keyPrefix !== "string" || !/^[0-9a-fA-F]+$/.test(keyPrefix)) {
      throw new Error("keyPrefix must be a non-empty hex string.");
    }
    if (keyPrefix.length > keyLength * 2) {
      throw new Error(
        \`keyPrefix (\${keyPrefix.length} hex characters) must not be longer than the key (keyLength: \${keyLength} bytes).\`
      );
    }
  }
  async function solveChallenge(options) {
    const {
      challenge,
      controller,
      counterMode = "uint32",
      counterStart = 0,
      counterStep = 1,
      deriveKey: deriveKey2,
      timeout = 9e4
    } = options;
    const { nonce, keyLength = 32, keyPrefix, salt } = challenge.parameters;
    assertKeyPrefix(keyPrefix, keyLength);
    const nonceBuf = hexToBuffer(nonce);
    const saltBuf = hexToBuffer(salt);
    const keyPrefixHex = keyPrefix.toLowerCase();
    const keyPrefixBuf = keyPrefix.length % 2 === 0 ? hexToBuffer(keyPrefix) : null;
    const password = new PasswordBuffer(nonceBuf, counterMode);
    const start = performance.now();
    let counter = counterStart;
    let iterations = 0;
    let derivedKeyHex = "";
    let lastYield = start;
    while (true) {
      if (controller?.signal.aborted || timeout && iterations % 10 === 0 && performance.now() - start > timeout) {
        return null;
      }
      const { derivedKey } = await deriveKey2(
        challenge.parameters,
        saltBuf,
        password.setCounter(counter)
      );
      if (iterations % 10 === 0 && performance.now() - lastYield > 200) {
        await delay(0);
        lastYield = performance.now();
      }
      if (keyPrefixBuf ? bufferStartsWith(derivedKey, keyPrefixBuf) : bufferToHex(derivedKey).startsWith(keyPrefixHex)) {
        derivedKeyHex = bufferToHex(derivedKey);
        break;
      }
      counter = counter + counterStep;
      iterations = iterations + 1;
    }
    return {
      counter,
      derivedKey: derivedKeyHex,
      time: timeDuration(start)
    };
  }
  function handler(options) {
    const { deriveKey: deriveKey2 } = options;
    let controller = void 0;
    self.onmessage = async (message) => {
      const { challenge, counterMode, counterStart, counterStep, timeout, type } = message.data;
      if (type === "abort") {
        controller?.abort();
      } else if (type === "work") {
        controller = new AbortController();
        let solution;
        try {
          solution = await solveChallenge({
            challenge,
            controller,
            counterStart,
            counterStep,
            deriveKey: deriveKey2,
            counterMode,
            timeout
          });
        } catch (err) {
          return self.postMessage({ error: err });
        }
        self.postMessage(solution);
      }
    };
  }
  async function deriveKey(parameters, salt, password) {
    const { algorithm, cost, keyLength = 32 } = parameters;
    assertAlgorithm(algorithm, ["PBKDF2/SHA-256", "PBKDF2/SHA-384", "PBKDF2/SHA-512"]);
    const passwordKey = await crypto.subtle.importKey(
      "raw",
      password,
      { name: "PBKDF2" },
      false,
      ["deriveBits"]
    );
    const derivedBits = await crypto.subtle.deriveBits(
      {
        name: "PBKDF2",
        salt,
        iterations: cost,
        hash: algorithm.slice("PBKDF2/".length)
      },
      passwordKey,
      keyLength * 8
    );
    return {
      parameters: {},
      derivedKey: new Uint8Array(derivedBits)
    };
  }
  handler({
    deriveKey
  });
})();
`,gs=typeof self<"u"&&self.Blob&&new Blob(["(self.URL || self.webkitURL).revokeObjectURL(self.location.href);",ps],{type:"text/javascript;charset=utf-8"});function wi(e){let t;try{if(t=gs&&(self.URL||self.webkitURL).createObjectURL(gs),!t)throw"";const n=new Worker(t,{name:e==null?void 0:e.name});return n.addEventListener("error",()=>{(self.URL||self.webkitURL).revokeObjectURL(t)}),n}catch{return new Worker("data:text/javascript;charset=utf-8,"+encodeURIComponent(ps),{name:e==null?void 0:e.name})}}const ms=`(function() {
  "use strict";
  function assertAlgorithm(algorithm, allowed) {
    if (!allowed.includes(algorithm)) {
      throw new Error(
        \`Unsupported algorithm: \${String(algorithm)}. Expected one of: \${allowed.join(", ")}.\`
      );
    }
  }
  function bufferStartsWith(buffer, prefix) {
    if (prefix.length > buffer.length) {
      return false;
    }
    for (let i = 0; i < prefix.length; i++) {
      if (buffer[i] !== prefix[i]) {
        return false;
      }
    }
    return true;
  }
  function bufferToHex(buffer) {
    return Array.from(new Uint8Array(buffer)).map((b) => b.toString(16).padStart(2, "0")).join("");
  }
  function concatBuffers(a, b) {
    const out = new Uint8Array(a.length + b.length);
    out.set(a, 0);
    out.set(b, a.length);
    return out;
  }
  function hexToBuffer(hex) {
    if (hex.length % 2 !== 0) {
      throw new Error(\`Hex string must have an even length. Got: \${hex}\`);
    }
    if (!/^[0-9a-fA-F]*$/.test(hex)) {
      throw new Error("Hex string contains non-hex characters.");
    }
    const buffer = new Uint8Array(hex.length / 2);
    for (let i = 0; i < buffer.length; i++) {
      buffer[i] = parseInt(hex.substring(i * 2, i * 2 + 2), 16);
    }
    return buffer;
  }
  async function delay(ms) {
    await new Promise((resolve) => setTimeout(resolve, ms));
  }
  function timeDuration(start) {
    return Math.floor((performance.now() - start) * 10) / 10;
  }
  var HmacAlgorithm = /* @__PURE__ */ ((HmacAlgorithm2) => {
    HmacAlgorithm2["SHA_256"] = "SHA-256";
    HmacAlgorithm2["SHA_384"] = "SHA-384";
    HmacAlgorithm2["SHA_512"] = "SHA-512";
    return HmacAlgorithm2;
  })(HmacAlgorithm || {});
  Object.values(HmacAlgorithm);
  const MAX_COUNTER = {
    string: Number.MAX_SAFE_INTEGER,
    uint32: 4294967295
  };
  function isValidCounter(n, mode) {
    return Number.isInteger(n) && n >= 0 && n <= MAX_COUNTER[mode];
  }
  class PasswordBuffer {
    constructor(nonce, mode = "uint32") {
      this.nonce = nonce;
      this.mode = mode;
      this.buffer = new Uint8Array(this.nonce.length + this.COUNTER_BYTES);
      this.buffer.set(this.nonce, 0);
      this.dataView = new DataView(this.buffer.buffer);
    }
    nonce;
    mode;
    COUNTER_BYTES = 4;
    buffer;
    dataView;
    encoder = new TextEncoder();
    /**
     * Appends the counter to the nonce buffer.
     * In 'string' mode, encodes the counter as a UTF-8 string.
     * In 'uint32' mode, writes the counter as a big-endian 32-bit integer.
     * Throws a RangeError unless the counter is an integer the mode encodes exactly.
     */
    setCounter(n) {
      if (!isValidCounter(n, this.mode)) {
        throw new RangeError(
          \`counter must be an integer from 0 to \${MAX_COUNTER[this.mode]}. Got: \${n}\`
        );
      }
      if (this.mode === "string") {
        return concatBuffers(this.nonce, this.encoder.encode(n.toString()));
      }
      this.dataView.setUint32(this.nonce.length, n, false);
      return this.buffer;
    }
  }
  function assertKeyPrefix(keyPrefix, keyLength) {
    if (typeof keyPrefix !== "string" || !/^[0-9a-fA-F]+$/.test(keyPrefix)) {
      throw new Error("keyPrefix must be a non-empty hex string.");
    }
    if (keyPrefix.length > keyLength * 2) {
      throw new Error(
        \`keyPrefix (\${keyPrefix.length} hex characters) must not be longer than the key (keyLength: \${keyLength} bytes).\`
      );
    }
  }
  async function solveChallenge(options) {
    const {
      challenge,
      controller,
      counterMode = "uint32",
      counterStart = 0,
      counterStep = 1,
      deriveKey: deriveKey2,
      timeout = 9e4
    } = options;
    const { nonce, keyLength = 32, keyPrefix, salt } = challenge.parameters;
    assertKeyPrefix(keyPrefix, keyLength);
    const nonceBuf = hexToBuffer(nonce);
    const saltBuf = hexToBuffer(salt);
    const keyPrefixHex = keyPrefix.toLowerCase();
    const keyPrefixBuf = keyPrefix.length % 2 === 0 ? hexToBuffer(keyPrefix) : null;
    const password = new PasswordBuffer(nonceBuf, counterMode);
    const start = performance.now();
    let counter = counterStart;
    let iterations = 0;
    let derivedKeyHex = "";
    let lastYield = start;
    while (true) {
      if (controller?.signal.aborted || timeout && iterations % 10 === 0 && performance.now() - start > timeout) {
        return null;
      }
      const { derivedKey } = await deriveKey2(
        challenge.parameters,
        saltBuf,
        password.setCounter(counter)
      );
      if (iterations % 10 === 0 && performance.now() - lastYield > 200) {
        await delay(0);
        lastYield = performance.now();
      }
      if (keyPrefixBuf ? bufferStartsWith(derivedKey, keyPrefixBuf) : bufferToHex(derivedKey).startsWith(keyPrefixHex)) {
        derivedKeyHex = bufferToHex(derivedKey);
        break;
      }
      counter = counter + counterStep;
      iterations = iterations + 1;
    }
    return {
      counter,
      derivedKey: derivedKeyHex,
      time: timeDuration(start)
    };
  }
  function handler(options) {
    const { deriveKey: deriveKey2 } = options;
    let controller = void 0;
    self.onmessage = async (message) => {
      const { challenge, counterMode, counterStart, counterStep, timeout, type } = message.data;
      if (type === "abort") {
        controller?.abort();
      } else if (type === "work") {
        controller = new AbortController();
        let solution;
        try {
          solution = await solveChallenge({
            challenge,
            controller,
            counterStart,
            counterStep,
            deriveKey: deriveKey2,
            counterMode,
            timeout
          });
        } catch (err) {
          return self.postMessage({ error: err });
        }
        self.postMessage(solution);
      }
    };
  }
  async function deriveKey(parameters, salt, password) {
    const { algorithm, keyLength = 32 } = parameters;
    assertAlgorithm(algorithm, ["SHA-256", "SHA-384", "SHA-512"]);
    const iterations = Math.max(1, parameters.cost);
    let derivedKey = concatBuffers(salt, password);
    for (let i = 0; i < iterations; i++) {
      derivedKey = new Uint8Array(await crypto.subtle.digest(algorithm, derivedKey));
    }
    return {
      parameters: {},
      derivedKey: derivedKey.slice(0, keyLength)
    };
  }
  handler({
    deriveKey
  });
})();
`,bs=typeof self<"u"&&self.Blob&&new Blob(["(self.URL || self.webkitURL).revokeObjectURL(self.location.href);",ms],{type:"text/javascript;charset=utf-8"});function yi(e){let t;try{if(t=bs&&(self.URL||self.webkitURL).createObjectURL(bs),!t)throw"";const n=new Worker(t,{name:e==null?void 0:e.name});return n.addEventListener("error",()=>{(self.URL||self.webkitURL).revokeObjectURL(t)}),n}catch{return new Worker("data:text/javascript;charset=utf-8,"+encodeURIComponent(ms),{name:e==null?void 0:e.name})}}return Mc(`:root {
  --altcha-border-color: var(--altcha-color-neutral);
  --altcha-border-width: 1px;
  --altcha-border-radius: 6px;
  --altcha-color-base: light-dark(oklch(100% 0.00011 271.152), oklch(20.904% 0.00002 271.152));
  --altcha-color-base-content: light-dark(
  	oklch(20.904% 0.00002 271.152),
  	oklch(100% 0.00011 271.152)
  );
  --altcha-color-error: oklch(51.284% 0.20527 28.678);
  --altcha-color-error-content: oklch(100% 0.00011 271.152);
  --altcha-color-neutral: light-dark(oklch(83.591% 0.0001 271.152), oklch(46.04% 0.00005 271.152));
  --altcha-color-neutral-content: light-dark(
  	oklch(46.76% 0.00005 271.152),
  	oklch(100% 0.00011 271.152)
  );
  --altcha-color-primary: oklch(40.279% 0.2449 268.131);
  --altcha-color-primary-content: oklch(100% 0.00011 271.152);
  --altcha-color-success: oklch(55.748% 0.18968 142.511);
  --altcha-color-success-content: oklch(100% 0.00011 271.152);
  --altcha-checkbox-border-color: light-dark(
  	oklch(66.494% 0.00233 15.434),
  	oklch(51.028% 0.00006 271.152)
  );
  --altcha-checkbox-border-radius: 5px;
  --altcha-checkbox-border-width: var(--altcha-border-width);
  --altcha-checkbox-outline: 2px solid var(--altcha-checkbox-outline-color);
  --altcha-checkbox-outline-color: -webkit-focus-ring-color;
  --altcha-checkbox-outline-offset: 2px;
  --altcha-checkbox-size: 22px;
  --altcha-checkbox-transition-duration: var(--altcha-transition-duration);
  --altcha-input-background-color: var(--altcha-color-base);
  --altcha-input-border-radius: 3px;
  --altcha-input-border-width: 1px;
  --altcha-input-color: var(--altcha-color-base-content);
  --altcha-max-width: 320px;
  --altcha-padding: 0.75rem;
  --altcha-popover-arrow-size: 6px;
  --altcha-popover-color: var(--altcha-border-color);
  --altcha-shadow: drop-shadow(3px 3px 6px oklch(0% 0 0 / 0.2));
  --altcha-spinner-color: var(--altcha-color-base-content);
  --altcha-switch-background-color: var(--altcha-color-neutral);
  --altcha-switch-border-radius: calc(infinity * 1px);
  --altcha-switch-height: var(--altcha-checkbox-size);
  --altcha-switch-padding: 0.25rem;
  --altcha-switch-width: calc(var(--altcha-checkbox-size) * 1.75);
  --altcha-switch-toggle-border-radius: 100%;
  --altcha-switch-toggle-color: var(--altcha-color-neutral-content);
  --altcha-switch-toggle-size: calc(
  	var(--altcha-switch-height) - calc(var(--altcha-switch-padding) * 2)
  );
  --altcha-transition-duration: 0.6s;
  --altcha-z-index: 99999999;
  --altcha-z-index-popover: 999999999;
}

@supports (-moz-appearance: none) {
  :root {
    --altcha-checkbox-outline-color: var(--altcha-color-primary);
  }
}
.altcha {
  all: revert-layer;
  display: none;
  font-family: inherit;
  font-size: inherit;
  position: relative;
}
.altcha[data-visible] {
  display: block;
}
.altcha-popover, .altcha-popover * {
  all: revert-layer;
  box-sizing: border-box;
  font-family: inherit;
  font-size: inherit;
  line-height: 1.25;
}
.altcha * {
  all: revert-layer;
  box-sizing: border-box;
  font-family: inherit;
  font-size: inherit;
  line-height: 1.25;
}
.altcha a, .altcha-popover a {
  color: currentColor;
  text-decoration: none;
}
.altcha a:hover, .altcha-popover a:hover {
  color: currentColor;
}
.altcha-main {
  align-items: start;
  background-color: var(--altcha-color-base);
  border: var(--altcha-border-width, 1px) solid var(--altcha-border-color);
  border-radius: var(--altcha-border-radius, 0);
  color: var(--altcha-color-base-content);
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  justify-content: space-between;
  padding: var(--altcha-padding);
  max-width: var(--altcha-max-width, 100%);
}
.altcha-main > * {
  display: flex;
  width: 100%;
}
.altcha-main > *:first-child {
  flex-grow: 1;
}
.altcha-checkbox-wrap {
  align-items: center;
  display: flex;
  flex-direction: row;
  flex-grow: 1;
  gap: 0.5rem;
}
.altcha-checkbox-wrap > * {
  display: flex;
}
.altcha-logo {
  opacity: 0.7;
}
.altcha-footer {
  align-items: center;
  display: flex;
  flex-grow: 1;
  gap: 0.5rem;
  justify-content: flex-end;
  font-size: 0.7rem;
  opacity: 0.7;
}
.altcha-footer p {
  margin: 0;
  padding: 0;
}
.altcha-error {
  font-size: 0.85rem;
}
.altcha-button {
  align-items: center;
  background: var(--altcha-color-primary);
  border: var(--altcha-input-border-width) solid var(--altcha-color-primary);
  border-radius: var(--altcha-input-border-radius);
  color: var(--altcha-color-primary-content);
  cursor: pointer;
  display: flex;
  font-size: 0.9rem;
  gap: 0.5rem;
  padding: 0.35rem;
}
.altcha-button:focus {
  border-color: var(--altcha-color-primary);
  outline: var(--altcha-checkbox-outline);
  outline-offset: var(--altcha-checkbox-outline-offset);
}
.altcha-button > .altcha-spinner, .altcha-button > svg {
  height: 20px;
  width: 20px;
}
.altcha-button-secondary {
  background: transparent;
  border-color: var(--altcha-color-neutral);
  color: var(--altcha-color-neutral-content);
}
.altcha-input {
  background: var(--altcha-input-background-color);
  border: var(--altcha-input-border-width) solid var(--altcha-color-neutral);
  border-radius: var(--altcha-input-border-radius);
  color: var(--altcha-input-color);
  flex-grow: 1;
  font-size: 1rem;
  min-width: 0;
  padding: 0.25rem;
  width: auto;
}
.altcha-input:focus {
  border-color: var(--altcha-color-primary);
  outline: var(--altcha-checkbox-outline);
  outline-offset: var(--altcha-checkbox-outline-offset);
}
.altcha-spinner {
  animation: altcha-rotate 0.6s linear infinite;
  border-radius: 100%;
  border: var(--altcha-checkbox-border-width) solid var(--altcha-spinner-color);
  border-bottom-color: transparent;
  border-right-color: transparent;
  opacity: 0.7;
}
.altcha-popover {
  background-color: var(--altcha-color-base);
  border: var(--altcha-border-width) solid var(--altcha-border-color);
  border-radius: var(--altcha-border-radius);
  color: var(--altcha-color-base-content);
  filter: var(--altcha-shadow);
  position: absolute;
  left: calc(var(--altcha-padding) / 2);
  max-width: calc(var(--altcha-max-width) - var(--altcha-padding));
  top: calc(var(--altcha-padding) + var(--altcha-checkbox-size) + var(--altcha-popover-arrow-size));
  z-index: var(--altcha-z-index-popover);
}
.altcha-popover-arrow {
  border: var(--altcha-popover-arrow-size) solid transparent;
  border-bottom-color: var(--altcha-popover-color);
  content: "";
  height: 0;
  left: calc(var(--altcha-checkbox-size) / 2);
  position: absolute;
  top: calc(var(--altcha-popover-arrow-size) * -2);
  width: 0;
}
.altcha-popover-content {
  max-height: 100dvh;
  overflow: auto;
  padding: var(--altcha-padding);
}
.altcha-popover[data-top=true][data-display=standard] {
  bottom: calc(100% - (var(--altcha-padding) - var(--altcha-popover-arrow-size)));
  top: auto;
}
.altcha-popover[data-top=true][data-display=standard] .altcha-popover-arrow {
  border-bottom-color: transparent;
  border-top-color: var(--altcha-popover-color);
  bottom: calc(var(--altcha-popover-arrow-size) * -2);
  top: auto;
}
.altcha-popover[data-variant=error] {
  --altcha-popover-color: var(--altcha-color-error);
  background-color: var(--altcha-color-error);
  border-color: var(--altcha-color-error);
  color: var(--altcha-color-error-content);
}
.altcha-popover[data-variant=error] .altcha-popover-content {
  padding: calc(var(--altcha-padding) / 1.5) var(--altcha-padding);
}
.altcha-popover[data-display=overlay] {
  animation: altcha-overlay-slidein 0.5s forwards;
  left: 50%;
  position: fixed;
  top: 45%;
  transform: translate(-50%, -50%);
  width: var(--altcha-max-width);
  z-index: var(--altcha-z-index);
}
.altcha-popover[data-display=bottomsheet] {
  animation: altcha-bottomsheet-slideup 0.5s forwards;
  border-bottom-left-radius: 0;
  border-bottom-right-radius: 0;
  border-bottom: 0;
  bottom: -100%;
  left: 50%;
  position: fixed;
  top: auto;
  transform: translate(-50%, 0);
  width: var(--altcha-max-width);
  z-index: var(--altcha-z-index);
}
.altcha-popover[data-display=bottomsheet] .altcha-popover-content {
  padding-bottom: calc(var(--altcha-padding) * 2);
}
.altcha-popover-backdrop {
  background: var(--altcha-color-base-content);
  bottom: 0;
  left: 0;
  opacity: 0.1;
  position: fixed;
  right: 0;
  top: 0;
  transition: opacity 0.5s;
  z-index: var(--altcha-z-index);
}
.altcha-popover-close {
  color: var(--altcha-color-base-content);
  cursor: pointer;
  display: inline-block;
  font-size: 1rem;
  height: 1.25rem;
  line-height: 0.95;
  position: absolute;
  right: 0;
  text-align: center;
  text-shadow: 0 0 1px var(--altcha-color-base);
  top: -1.5rem;
  width: 1.25rem;
  z-index: var(--altcha-z-index);
}
[dir=rtl] .altcha-popover {
  left: auto;
  right: calc(var(--altcha-padding) / 2);
}
[dir=rtl] .altcha-popover-arrow {
  left: auto;
  right: calc(var(--altcha-checkbox-size) / 2);
}
[dir=rtl] .altcha-popover-close {
  left: 0;
  right: auto;
}
.altcha-popover[data-display=bottomsheet] .altcha-footer, .altcha-popover[data-display=overlay] .altcha-footer {
  align-items: center;
  justify-content: center;
  padding-top: 1rem;
  gap: 0.5rem;
}
.altcha-popover[data-display=bottomsheet] .altcha-footer svg, .altcha-popover[data-display=overlay] .altcha-footer svg {
  height: 18px;
  width: 18px;
  vertical-align: middle;
}
.altcha-code-challenge > form {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}
.altcha-code-challenge-title {
  font-weight: 600;
}
.altcha-code-challenge-text {
  font-size: 0.85rem;
}
.altcha-code-challenge-image {
  background: white;
  border: var(--altcha-input-border-width) solid var(--altcha-color-neutral);
  border-radius: var(--altcha-input-border-radius);
  object-fit: contain;
  height: 50px;
}
.altcha-code-challenge-row {
  display: flex;
  gap: 0.5rem;
}
.altcha-code-challenge-buttons {
  align-items: center;
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  margin-top: var(--altcha-padding);
  justify-content: space-between;
}
.altcha-code-challenge-buttons button {
  justify-content: center;
  width: 100%;
}
.altcha-checkbox {
  cursor: pointer;
  height: var(--altcha-checkbox-size);
  position: relative;
  width: var(--altcha-checkbox-size);
}
.altcha-checkbox input {
  appearance: none;
  background: var(--altcha-input-background-color);
  border: var(--altcha-checkbox-border-width, 2px) solid var(--altcha-checkbox-border-color);
  border-radius: var(--altcha-checkbox-border-radius);
  cursor: pointer;
  height: var(--altcha-checkbox-size);
  left: 0;
  margin: 0;
  padding: 0;
  position: absolute;
  top: 0;
  width: var(--altcha-checkbox-size);
}
@supports (hanging-punctuation: first) and (font: -apple-system-body) and (-webkit-appearance: none) {
  .altcha-checkbox input {
    /* Safari-only: fixes focus outline */
  }
  .altcha-checkbox input:focus {
    outline-width: 2px;
    outline-style: solid;
  }
}
.altcha-checkbox input:before {
  border-radius: var(--altcha-checkbox-border-radius);
  content: "";
  width: 100%;
  height: 100%;
  background: var(--altcha-color-neutral);
  display: block;
  transform: scale(0);
}
.altcha-checkbox input:checked {
  background-color: var(--altcha-color-success);
  border-color: var(--altcha-color-success);
}
.altcha-checkbox input:checked::before {
  background-color: var(--altcha-color-success);
  opacity: 0;
  transform: scale(2.2);
  transition: all var(--altcha-checkbox-transition-duration) ease;
  transition-delay: 0.1s;
}
.altcha-checkbox svg {
  --altcha-radio-svg-size: calc(var(--altcha-checkbox-size) * 0.5);
  --altcha-radio-svg-offset: calc(var(--altcha-checkbox-size) * 0.25);
  fill: none;
  left: var(--altcha-radio-svg-offset);
  height: var(--altcha-radio-svg-size);
  opacity: 0;
  position: absolute;
  stroke: currentColor;
  stroke-width: 2;
  stroke-linecap: round;
  stroke-linejoin: round;
  stroke-dasharray: 16px;
  stroke-dashoffset: 16px;
  top: var(--altcha-radio-svg-offset);
  transform: translate3d(0, 0, 0);
  width: var(--altcha-radio-svg-size);
}
.altcha-checkbox input:checked + svg {
  color: var(--altcha-color-success-content);
  opacity: 1;
  stroke-dashoffset: 0;
  transition: all var(--altcha-checkbox-transition-duration) ease;
  transition-delay: 0.1s;
}
.altcha-checkbox-spinner {
  display: none;
  left: 0;
  height: var(--altcha-checkbox-size);
  position: absolute;
  top: 0;
  width: var(--altcha-checkbox-size);
}
.altcha-checkbox[data-loading=true] input {
  appearance: none;
  opacity: 0;
  pointer-events: none;
}
.altcha-checkbox[data-loading=true] .altcha-checkbox-spinner {
  display: block;
}
.altcha-checkbox-native {
  height: var(--altcha-checkbox-size);
  position: relative;
  width: var(--altcha-checkbox-size);
}
.altcha-checkbox-native input {
  height: var(--altcha-checkbox-size);
  margin: 0;
  width: var(--altcha-checkbox-size);
}
.altcha-checkbox-native-spinner {
  display: none;
  left: 0;
  height: var(--altcha-checkbox-size);
  position: absolute;
  top: 0;
  width: var(--altcha-checkbox-size);
}
.altcha-checkbox-native[data-loading=true] input {
  appearance: none;
  opacity: 0;
  pointer-events: none;
}
.altcha-checkbox-native[data-loading=true] .altcha-checkbox-native-spinner {
  display: block;
}
.altcha-switch {
  align-items: center;
  border-radius: var(--altcha-switch-border-radius);
  background-color: var(--altcha-switch-background-color);
  display: flex;
  height: var(--altcha-switch-height);
  padding: var(--altcha-switch-padding);
  position: relative;
  width: var(--altcha-switch-width);
}
.altcha-switch:focus-within {
  outline: var(--altcha-checkbox-outline);
  outline-offset: var(--altcha-checkbox-outline-offset);
}
.altcha-switch input {
  appearance: none;
  cursor: pointer;
  height: 100%;
  left: 0;
  opacity: 0;
  position: absolute;
  top: 0;
  width: 100%;
}
.altcha-switch-toggle {
  align-items: center;
  background-color: var(--altcha-switch-toggle-color);
  border-radius: var(--altcha-switch-toggle-border-radius);
  cursor: pointer;
  display: flex;
  height: var(--altcha-switch-toggle-size);
  justify-content: center;
  left: var(--altcha-switch-padding);
  position: absolute;
  transition: width 150ms ease-out, left 150ms ease-out;
  width: var(--altcha-switch-toggle-size);
}
.altcha-switch-spinner {
  display: none;
  height: var(--altcha-switch-toggle-size);
  width: var(--altcha-switch-toggle-size);
}
.altcha-switch[data-loading=true] {
  pointer-events: none;
}
.altcha-switch[data-loading=true] .altcha-switch-spinner {
  display: block;
}
.altcha-switch[data-loading=true] .altcha-switch-toggle {
  background-color: transparent;
  left: calc(50% - var(--altcha-switch-toggle-size) / 2);
}
[data-state=verified] .altcha-switch {
  --altcha-switch-background-color: var(--altcha-color-success);
}
[data-state=verified] .altcha-switch-toggle {
  background-color: var(--altcha-color-success-content);
  left: calc(100% - var(--altcha-switch-height) + var(--altcha-switch-padding));
}
[dir=rtl] .altcha-switch-toggle {
  left: calc(100% - var(--altcha-switch-height) + var(--altcha-switch-padding));
}
[dir=rtl][data-state=verified] .altcha-switch-toggle {
  left: var(--altcha-switch-padding);
}
.altcha-floating-arrow {
  border: 6px solid transparent;
  border-bottom-color: var(--altcha-border-color);
  content: "";
  height: 0;
  left: 12px;
  position: absolute;
  top: -12px;
  width: 0;
}
.altcha-overlay-backdrop {
  bottom: 0;
  left: 0;
  position: fixed;
  right: 0;
  top: 0;
  transition: opacity var(--altcha-transition-duration);
  z-index: var(--altcha-z-index);
}
.altcha-overlay-close {
  display: inline-block;
  color: currentColor;
  cursor: pointer;
  font-size: 1rem;
  height: 1rem;
  line-height: 0.85;
  position: absolute;
  right: 0;
  text-align: center;
  text-shadow: 0 0 1px var(--altcha-color-base);
  top: -1.5rem;
  width: 1rem;
  z-index: var(--altcha-z-index);
}
.altcha[data-display=overlay] {
  animation: altcha-overlay-slidein var(--altcha-transition-duration) forwards;
  filter: var(--altcha-shadow);
  left: 50%;
  opacity: 0;
  position: fixed;
  top: 45%;
  transform: translate(-50%, -50%);
  z-index: var(--altcha-z-index);
}
.altcha[data-display=overlay] .altcha-main {
  width: var(--altcha-max-width);
}
.altcha[data-display=floating] {
  display: none;
  filter: var(--altcha-shadow);
  left: var(--altcha-floating-left, -100%);
  position: fixed;
  top: var(--altcha-floating-top, -100%);
  z-index: var(--altcha-z-index);
}
.altcha[data-display=floating] .altcha-main {
  width: var(--altcha-max-width);
}
.altcha[data-display=floating][data-floating-position=top] .altcha-floating-arrow {
  border-bottom-color: transparent;
  border-top-color: var(--altcha-border-color);
  bottom: -12px;
  top: auto;
}
.altcha[data-display=floating][data-visible] {
  display: flex;
}
.altcha[data-display=bar] {
  bottom: -100%;
  filter: var(--altcha-shadow);
  left: 0;
  position: fixed;
  right: 0;
  transition: bottom var(--altcha-transition-duration), top var(--altcha-transition-duration);
  z-index: var(--altcha-z-index);
}
.altcha[data-display=bar] .altcha-main {
  align-items: center;
  border-radius: 0;
  border-width: var(--altcha-border-width) 0 0 0;
  flex-direction: row;
  max-width: 100% !important;
}
.altcha[data-display=bar] .altcha-main > * {
  width: auto;
}
.altcha[data-display=bar][data-placement=top] {
  bottom: auto;
  top: -100%;
}
.altcha[data-display=bar][data-placement=top] .altcha-main {
  border-width: 0 0 var(--altcha-border-width) 0;
}
.altcha[data-display=bar][data-placement=bottom]:not([data-state=unverified]) {
  bottom: 0;
}
.altcha[data-display=bar][data-placement=top]:not([data-state=unverified]) {
  top: 0;
}
.altcha[data-display=invisible] {
  display: none;
}

@keyframes altcha-rotate {
  0% {
    transform: rotate(0deg);
  }
  100% {
    transform: rotate(360deg);
  }
}
@keyframes altcha-bottomsheet-slideup {
  100% {
    bottom: 0;
  }
}
@keyframes altcha-overlay-slidein {
  100% {
    opacity: 1;
    top: 50%;
  }
}`),$altcha.algorithms.set("SHA-256",()=>new yi),$altcha.algorithms.set("SHA-384",()=>new yi),$altcha.algorithms.set("SHA-512",()=>new yi),$altcha.algorithms.set("PBKDF2/SHA-256",()=>new wi),$altcha.algorithms.set("PBKDF2/SHA-384",()=>new wi),$altcha.algorithms.set("PBKDF2/SHA-512",()=>new wi),Us}Qu();const Ia=()=>{};function ef(E,k){return E!=E?k==k:E!==k||E!==null&&typeof E=="object"||typeof E=="function"}function tf(E,k,P){if(E==null)return k(void 0),Ia;const J=rf(()=>E.subscribe(k,P));return J.unsubscribe?()=>J.unsubscribe():J}const wr=[];function nf(E,k=Ia){let P=null;const J=new Set;function $e(ge){if(ef(E,ge)&&(E=ge,P)){const ue=!wr.length;for(const me of J)me[1](),wr.push(me,E);if(ue){for(let me=0;me<wr.length;me+=2)wr[me][0](wr[me+1]);wr.length=0}}}function Me(ge){$e(ge(E))}function A(ge,ue=Ia){const me=[ge,ue];return J.add(me),J.size===1&&(P=k($e,Me)||Ia),ge(E),()=>{J.delete(me),J.size===0&&P&&(P(),P=null)}}return{set:$e,update:Me,subscribe:A}}function Ra(E){let k;return tf(E,P=>k=P)(),k}let Ni=!1;function rf(E){var k=Ni;try{return Ni=!0,E()}finally{Ni=k}}function Vs(E){const k={get:P=>Ra(k.store)[P],set:(P,J)=>{typeof P=="string"?Object.assign(Ra(k.store),{[P]:J}):Object.assign(Ra(k.store),P),k.store.set(Ra(k.store))},store:nf(E)};return k}globalThis.$altcha=globalThis.$altcha||{algorithms:new Map,defaults:Vs({}),i18n:Vs({}),instances:new Set,plugins:new Set};const af={ariaLinkLabel:"Altcha (官方网站)",enterCode:"输入代码",enterCodeAria:"输入您听到的代码。按空格键播放音频。",error:"验证失败。稍后再试。",expired:"验证已过期。请重试。",footer:'由 <a href="https://altcha.org/" target="_blank" rel="noopener" aria-label="Altcha (官方网站，在新标签页中打开)">ALTCHA</a> 保护',getAudioChallenge:"获取音频挑战",label:"我不是机器人",loading:"加载中...",reload:"重新加载",verify:"验证",verificationRequired:"需要验证！",verified:"已验证",verifying:"正在验证...",waitAlert:"正在验证... 请稍等。",cancel:"取消",enterCodeFromImage:"为继续操作，请输入下图中显示的验证码。"};globalThis.$altcha.i18n.set("zh-cn",af);let ta=null;const Mi=new WeakMap;function of(){return window.turnstile?Promise.resolve(window.turnstile):ta||(ta=new Promise((E,k)=>{const P=document.createElement("script"),J=()=>{clearTimeout($e),P.remove(),ta=null,k(new Error("Turnstile 服务无法加载，请稍后重试"))},$e=window.setTimeout(J,15e3);P.src="https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit",P.async=!0,P.addEventListener("error",J,{once:!0}),P.addEventListener("load",()=>{clearTimeout($e),window.turnstile?E(window.turnstile):J()},{once:!0}),document.head.append(P)}),ta)}async function sf(E,k,P,J,$e){var A;const Me=await of();if(J.aborted)throw new DOMException("已取消","AbortError");return(A=Mi.get(E))==null||A(),new Promise((ge,ue)=>{let me=!1,Ue;const ae=(Ee,Y)=>{clearTimeout(Re),!me&&(me=!0,Ee?ge(Ee):ue(Y??new Error("Turnstile 未完成，请重新验证")))},le=()=>{Ue&&Me.remove(Ue),Mi.delete(E),J.removeEventListener("abort",le),ae(void 0,new DOMException("已取消","AbortError"))},Re=window.setTimeout(()=>{Ue&&Me.remove(Ue),ae(void 0,new Error("Turnstile 验证超时，请重试"))},12e4);J.addEventListener("abort",le,{once:!0}),Mi.set(E,le);try{Ue=Me.render(E,{sitekey:k,action:P,language:"zh-CN",callback:Ee=>ae(Ee),"error-callback":()=>{$e(),ae()},"expired-callback":()=>{$e(),ae(void 0,new Error("Turnstile 验证已过期，请重试"))}})}catch(Ee){J.removeEventListener("abort",le),ae(void 0,Ee instanceof Error?Ee:new Error("Turnstile 无法显示，请重试"))}})}const lf=re.forwardRef(function({purpose:k},P){const J=re.useRef(null),$e=re.useRef(async()=>{throw new Error("人机验证尚未就绪")}),Me=re.useRef(()=>{}),[A,ge]=re.useState(""),[ue,me]=re.useState(0);return re.useImperativeHandle(P,()=>({solve:Ue=>$e.current(Ue),reset:()=>Me.current()}),[]),re.useEffect(()=>{const Ue=J.current;if(!Ue)return;const ae=new AbortController,le=document.createElement("altcha-widget"),Re=document.createElement("div");le.setAttribute("language","zh-cn"),le.setAttribute("workers","2"),Ue.append(le);let Ee=null,Y=null;const de=async Te=>{if(ae.signal.aborted)throw new Error("人机验证已取消");if((Y==null?void 0:Y.purpose)===Te&&Y.expires>Date.now())return Y.result;if(Ee){if(Ee.purpose===Te)return Ee.promise;await Ee.promise.catch(()=>{})}const $t=(async()=>{var wt;ge("");const Pe=crypto.randomUUID().replaceAll("-",""),fe=await yr(`/auth/human/challenge?purpose=${encodeURIComponent(Te)}`,"GET",void 0,{traceId:Pe});if(ae.signal.aborted)throw new Error("人机验证已取消");let Ie;if(fe.provider==="turnstile"){le.remove(),Re.replaceChildren(),Ue.append(Re);const ze=performance.now(),Be=await sf(Re,fe.sitekey??"",Te,ae.signal,()=>{Y=null,ge("Turnstile 验证已失效，请重新验证")});if(await new Promise(ce=>{var Ke;const ye=setTimeout(ce,Math.max(0,Number(((Ke=fe.parameters.data)==null?void 0:Ke.minimumSeconds)??2)*1e3-(performance.now()-ze)));ae.signal.addEventListener("abort",()=>{clearTimeout(ye),ce()},{once:!0})}),ae.signal.aborted)throw new Error("人机验证已取消");Ie={altcha:btoa(JSON.stringify({challenge:{signature:fe.signature}})),turnstile:Be,traceId:Pe}}else{Re.remove(),le.isConnected||Ue.append(le),le.reset(),await le.configure({challenge:fe,auto:"off",workers:2,language:"zh-cn",minDuration:Number(((wt=fe.parameters.data)==null?void 0:wt.minimumSeconds)??2)*1e3,humanInteractionSignature:!1});const ze=await le.verify({controller:ae});if(!(ze!=null&&ze.payload)||ae.signal.aborted)throw new Error("人机验证未完成，请重试");Ie={altcha:ze.payload,traceId:Pe}}return Y={purpose:Te,result:Ie,expires:Number(fe.parameters.expiresAt)*1e3},Ie})();Ee={purpose:Te,promise:$t};try{return await $t}catch(Pe){throw ae.signal.aborted||ge(Di(Pe,{}).message),Pe}finally{(Ee==null?void 0:Ee.promise)===$t&&(Ee=null)}};$e.current=de,Me.current=()=>{Y=null,me(Te=>Te+1)};const ht=()=>{(le.getState()==="expired"||le.getState()==="error")&&(Y=null)};return le.addEventListener("statechange",ht),de(k).catch(()=>{}),()=>{ae.abort(),le.removeEventListener("statechange",ht),le.remove(),Re.remove()}},[k,ue]),$.jsxs("div",{className:"stack","data-tour":"human-verification",children:[$.jsx("div",{ref:J,className:"human-verification","aria-label":"人机验证"}),A&&$.jsxs(On,{tone:"bad",children:[A,$.jsx(Nn,{type:"button",variant:"link",onClick:()=>me(Ue=>Ue+1),children:"重新验证"})]})]})}),ji={login:"欢迎回来",reset:"恢复账户",register:"创建账户"},cf={login:"登录 Weir，管理你的节点与订阅。",reset:"通过邮箱验证码设置新密码。原有会话会被撤销。",register:"邀请码可附带初始套餐；其余节点与订阅权限由管理员分配。"},uf={invalid_email:"email",email_taken:"email",email_suffix_denied:"email",email_disposable:"email",email_mx_missing:"email",email_mx_unavailable:"email",email_verification_required:"email",weak_password:"password",invalid_password:"password",invalid_credentials:"password",invalid_verification_code:"code",invalid_email_code:"code",invalid_code:"code",invalid_second_factor:"code",invalid_access_code:"invite_code",access_code_cooldown:"invite_code",second_factor_required:"code"};function bf({done:E}){var _n,xn,kn,En,Sn,Cn,Sr,Cr,ia,oa;const k=re.useId(),P=re.useRef(null),[J,$e]=Nu(),Me=J.get("auth"),A=Me==="verify"?"register":Me==="reset"||Me==="register"?Me:"login",ge=Mu();ju({page:"登录",tab:ji[A]});const ue=Du({queryKey:["auth-policy"],queryFn:()=>yr("/public"),retry:!1}),[me,Ue]=re.useState(""),[ae,le]=re.useState(""),[Re,Ee]=re.useState(""),[Y,de]=re.useState(""),[ht,Te]=re.useState(""),[$t,Pe]=re.useState(""),[fe,Ie]=re.useState(!1),[wt,ze]=re.useState(null),[Be,ce]=re.useState(""),ye=re.useMemo(()=>Fu(wt),[wt]),Ke=re.useMemo(()=>{if(Y||A==="login"||!ae||Ds(ae))return"";const F=Uu(ae,me);return F.weak?Hu(F.reason):""},[Y,A,ae,me]),et=F=>ze(Di(F,uf)),[Le,Ht]=re.useState(0),Rt=re.useRef(null),[Vt,Mn]=re.useState(!1),[Qn,an]=re.useState("");Vu(Y?"验证身份":ji[A]);const xr=!Y&&(A!=="login"||Vt||!!((_n=ue.data)!=null&&_n.human_login_required)),on=F=>{F instanceof Wu&&(F.code==="human_verification_required"||F.code==="human_verification_invalid")&&Mn(!0),et(F)},sn=re.useRef(null),ln=re.useRef(E);ln.current=E;const[Pt,cn]=re.useState("");re.useEffect(()=>{var yt;if(cn(""),A!=="login"||Y||!((yt=ue.data)!=null&&yt.passkey_enabled))return;const F=new AbortController;return sn.current=F,Zu(F.signal).then(It=>{It&&!F.signal.aborted&&($e({},{replace:!0}),ln.current())}).catch(It=>{F.signal.aborted||cn(`通行密钥暂不可用：${Di(It,{}).message}仍可使用密码登录。`)}),()=>{F.abort(),sn.current===F&&(sn.current=null)}},[A,Y,(xn=ue.data)==null?void 0:xn.passkey_enabled,$e]),re.useEffect(()=>{if(!Le)return;const F=window.setTimeout(()=>Ht(yt=>Math.max(0,yt-1)),1e3);return()=>clearTimeout(F)},[Le]),re.useEffect(()=>{de(""),Te(""),le(""),Ee(""),ze(null),Mn(!1)},[A]);const er=A==="register"&&!((kn=ue.data)!=null&&kn.registration_enabled)||A==="reset"&&!((En=ue.data)!=null&&En.password_reset),La=!!Y||A==="reset"||A==="register"&&((Sn=ue.data)==null?void 0:Sn.email_verification);function tr(F){fe||(de(""),Te(""),ze(null),ce(""),$e(F==="login"?{}:{auth:F},{replace:!0}))}function jn(){le(""),Te(""),$e({},{replace:!0}),E()}async function kr(){var F,yt,It,Lt;if(!er){(F=sn.current)==null||F.abort(),Ie(!0),ze(null),ce("");try{if(Y){await yr("/auth/mfa","POST",{challenge:Y,code:ht}),jn();return}if(A==="login"){const un=xr?await((yt=Rt.current)==null?void 0:yt.solve("login")):void 0;if(xr&&!un)throw new Error("请等待人机验证就绪");const Ar=await yr("/auth/login","POST",{email:me,password:ae,website:Qn,altcha:un==null?void 0:un.altcha},{traceId:un==null?void 0:un.traceId});le(""),Ar.mfa_required&&Ar.challenge?(de(Ar.challenge),Te("")):jn();return}const An=A==="reset"?"/auth/reset":"/auth/register",nr=await((It=Rt.current)==null?void 0:It.solve(A));if(!nr)throw new Error("请等待人机验证就绪");await yr(An,"POST",{email:me,password:ae,code:ht,invite_code:A==="register"?$t:void 0,website:Qn,altcha:nr.altcha,turnstile:nr.turnstile},{traceId:nr.traceId}),tr("login"),le(""),Ee(""),Te(""),$e({},{replace:!0}),ce(A==="reset"?"密码已重设，请使用新密码登录。":"账户创建成功，请登录查看初始套餐与授权。")}catch(An){on(An)}finally{(Lt=Rt.current)==null||Lt.reset(),Ie(!1)}}}async function Er(){var F,yt,It;if(!(!((F=P.current)!=null&&F.reportValidity())||fe||Le)){Ie(!0),ze(null),ce("");try{const Lt=await((yt=Rt.current)==null?void 0:yt.solve("email"));if(!Lt)throw new Error("请等待人机验证就绪");const An=await yr("/auth/email","POST",{email:me,purpose:A==="reset"?"reset":"register",invite_code:A==="register"?$t:void 0,altcha:Lt.altcha,turnstile:Lt.turnstile,website:Qn},{traceId:Lt.traceId});Ht(An.retry_after??60),ce(`若此邮箱符合条件，验证码将发送到邮箱；请检查收件箱与垃圾邮件。验证码 ${An.expires_in??600} 秒有效。`)}catch(Lt){et(Lt)}finally{(It=Rt.current)==null||It.reset(),Ie(!1)}}}return $.jsxs("main",{className:"auth-screen",children:[$.jsx(zu,{demo:!0,centerLon:-35}),$.jsxs("div",{className:"auth-container",children:[$.jsx("a",{href:"/",className:"auth-brand","aria-label":`${ge.name} 首页`,children:$.jsx(Bu,{})}),$.jsx("h1",{className:"auth-title",children:Y?"验证你的身份":ji[A]}),$.jsx("p",{className:"auth-subtitle",children:Y?"输入身份验证器中的六位验证码，或使用一枚未使用的恢复码。":A==="login"?`登录 ${ge.name}，管理你的节点与订阅。`:cf[A]}),$.jsx(Ku,{className:"auth-card",size:"lg",children:$.jsxs(qu,{children:[ue.isPending&&$.jsx("p",{className:"auth-hint",role:"status",children:"正在读取登录方式…"}),ue.isError&&$.jsxs(On,{tone:"bad",children:["登录方式暂时无法读取。",$.jsx(Nn,{type:"button",variant:"link",onClick:()=>ue.refetch(),children:"重新读取"})]}),er&&!ue.isPending?$.jsx("div",{className:"stack",children:$.jsx(On,{tone:"warn",role:"status",children:ue.isError?"当前账户策略未知，请重新读取后再继续。":A==="register"?"注册暂未开放，请联系管理员创建账户。":"尚未配置邮件服务，无法找回密码。"})}):$.jsxs(Gu,{busy:fe,errors:ye,onSubmit:()=>void kr(),className:"auth-form",children:[$.jsxs("div",{className:"auth-honeypot","aria-hidden":"true",inert:!0,children:[$.jsx("label",{htmlFor:k+"website",children:"网站"}),$.jsx(Li,{id:k+"website",name:"website",autoComplete:"off",tabIndex:-1,value:Qn,onChange:F=>an(F.target.value)})]}),!1,!Y&&$.jsx(ea,{label:"邮箱",htmlFor:k+"email",name:"email",children:$.jsx(Li,{ref:P,id:k+"email",type:"email",autoComplete:A==="login"?"username webauthn":"username",required:!0,value:me,onChange:F=>Ue(F.target.value),placeholder:"you@example.com"})}),!Y&&$.jsx(ea,{label:A==="reset"?"新密码":"密码",htmlFor:k+"password",name:"password",hint:A!=="login"?"至少 6 个字符。":void 0,customError:A!=="login"&&ae?Ds(ae):"",children:$.jsx(Oi,{id:k+"password",autoComplete:A==="login"?"current-password":"new-password",required:!0,value:ae,onChange:F=>le(F.target.value)})}),Ke&&$.jsx(On,{tone:"warn",role:"status",children:Ke}),!Y&&(A==="reset"||A==="register")&&$.jsx(ea,{label:"确认密码",htmlFor:k+"confirm",customError:Re&&Re!==ae?"两次输入的密码不一致":"",children:$.jsx(Oi,{id:k+"confirm",autoComplete:"new-password",required:!0,value:Re,onChange:F=>Ee(F.target.value)})}),A==="register"&&((Cn=ue.data)==null?void 0:Cn.invite_required)&&$.jsx(ea,{label:"邀请码",name:"invite_code",hint:"由管理员提供，一码一用；发送验证码前会先校验。",children:$.jsx(Oi,{required:!0,minLength:51,maxLength:51,autoComplete:"off",value:$t,onChange:F=>Pe(F.target.value.trim())})}),La&&$.jsxs(ea,{label:Y?"验证码 / 恢复码":"邮箱验证码",htmlFor:k+"code",name:"code",children:[$.jsx(Li,{id:k+"code",autoComplete:"one-time-code",autoFocus:!!Y,required:!0,value:ht,onChange:F=>Te(F.target.value.trim())}),!Y&&$.jsx(Nn,{type:"button",variant:"outline",disabled:Le>0,onClick:Er,children:Le?`${Le} 秒后重新发送`:"发送验证码"})]}),xr&&$.jsx(lf,{ref:Rt,purpose:A}),wt&&!wt.field&&$.jsx(On,{tone:"bad",children:wt.message}),Pt&&A==="login"&&$.jsx(On,{tone:"warn",children:Pt}),A==="register"&&!!((Cr=(Sr=ue.data)==null?void 0:Sr.registration_email_suffixes)!=null&&Cr.length)&&$.jsxs(On,{children:["允许的邮箱后缀：",ue.data.registration_email_suffixes.join("、")]}),Be&&$.jsx(On,{tone:"ok",role:"status",children:Be}),$.jsxs(Nn,{type:"submit",disabled:ue.isPending||!!er,busy:fe,busyText:"正在验证…",children:[Y?"验证并登录":A==="login"?"登录":A==="reset"?"重设密码":"创建账户",$.jsx(Ju,{size:16})]})]},`${A}:${Y?"second-factor":"credentials"}`),$.jsxs("nav",{className:"auth-links","aria-label":"账户操作",children:[Y?$.jsxs(Nn,{type:"button",variant:"link",disabled:fe,onClick:()=>{de(""),Te(""),ze(null)},children:[$.jsx(Fs,{size:14}),"重新登录"]}):A!=="login"?$.jsxs(Nn,{type:"button",variant:"link",disabled:fe,onClick:()=>tr("login"),children:[$.jsx(Fs,{size:14}),"返回登录"]}):$.jsxs($.Fragment,{children:[((ia=ue.data)==null?void 0:ia.password_reset)&&$.jsx(Nn,{type:"button",variant:"link",disabled:fe,onClick:()=>tr("reset"),children:"忘记密码"}),((oa=ue.data)==null?void 0:oa.registration_enabled)&&$.jsx(Nn,{type:"button",variant:"link",onClick:()=>tr("register"),children:"注册账户"})]}),Yu(ge.support_url)&&$.jsx("a",{href:ge.support_url,target:"_blank",rel:"noopener noreferrer",className:"text-meta text-[var(--weir-ink-3)] underline underline-offset-4 hover:text-[var(--weir-ink)]",children:"帮助与支持"})]})]})})]})]})}export{bf as LoginPage};
