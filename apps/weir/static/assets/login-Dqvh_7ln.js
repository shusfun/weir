var Ou=Object.defineProperty;var Fs=E=>{throw TypeError(E)};var Lu=(E,k,I)=>k in E?Ou(E,k,{enumerable:!0,configurable:!0,writable:!0,value:I}):E[k]=I;var N=(E,k,I)=>Lu(E,typeof k!="symbol"?k+"":k,I),Li=(E,k,I)=>k.has(E)||Fs("Cannot "+I);var d=(E,k,I)=>(Li(E,k,"read from private field"),I?I.call(E):k.get(E)),D=(E,k,I)=>k.has(E)?Fs("Cannot add the same private member more than once"):k instanceof WeakSet?k.add(E):k.set(E,I),O=(E,k,I,Z)=>(Li(E,k,"write to private field"),Z?Z.call(E,I):k.set(E,I),I),K=(E,k,I)=>(Li(E,k,"access private method"),I);import{r as te,j as S,N as Ln,n as Nn,c as yr,cJ as Ui,q as Nu,c_ as Mu,e as ju,s as Du,dG as Fu,db as Us,dc as Uu,dd as Hu,d6 as Vu,ei as zu,ej as Bu,C as Ku,aW as qu,am as Gu,at as Ni,an as Qr,bp as Mi,bw as Yu,cI as Wu,a7 as Ju}from"./index-MsHqHeeI.js";import{c as Zu,O as Xu}from"./passkey-D5FNSs81.js";import{A as Qu}from"./arrow-right-ozYiHKvV.js";import{A as Hs}from"./arrow-left-07_kLCGy.js";var Vs={},zs;function tf(){var _s,fr,In,qn,dr,hr,vr,vn,pr,dt,Hr,pn,Ft,tn,gr,Gn,se,Hi,ta,Vi,Ks,qs,_r,ef,na,xs,ks,bt,Vr,Et,Yn,rt,wt,at,yt,nn,Wn,Pn,mr,zr,Br,gn,Ca,le,Gs,Ys,zi,Ws,Bi,ra,Oa,Ki,qi,Ut,mn,Ht,Jn,Kr,Aa,ki,bn,St;if(zs)return Vs;zs=1;const E=!1;var k=Array.isArray,I=Array.prototype.indexOf,Z=Array.prototype.includes,Re=Array.from,Me=Object.keys,T=Object.defineProperty,pe=Object.getOwnPropertyDescriptor,ue=Object.getOwnPropertyDescriptors,ge=Object.prototype,Ue=Array.prototype,ae=Object.getPrototypeOf,ce=Object.isExtensible;const Ie=()=>{};function ke(e){for(var t=0;t<e.length;t++)e[t]()}function q(){var e,t,n=new Promise((r,a)=>{e=r,t=a});return{promise:n,resolve:e,reject:t}}const fe=2,st=4,Ee=8,Rt=1<<24,$e=16,Se=32,ze=64,lt=128,et=256,Pe=512,oe=1024,me=2048,Oe=4096,Be=8192,Ye=16384,zt=32768,It=1<<25,Pt=65536,Ot=1<<17,Na=1<<18,Bt=1<<19,Qn=1<<20,sn=65536,yn=1<<21,_n=1<<22,pt=1<<23,ln=Symbol("$state"),xr=Symbol("component"),aa=Symbol("legacy props"),kr=Symbol(""),er=Symbol("attributes"),xn=Symbol("class"),tr=Symbol("style"),Mn=Symbol("text"),jn=Symbol("form reset"),kn=new class extends Error{constructor(){super(...arguments);N(this,"name","StaleReactionError");N(this,"message","The reaction that called `getAbortSignal()` was re-run or destroyed")}},En=!!((_s=globalThis.document)!=null&&_s.contentType)&&globalThis.document.contentType.includes("xml"),Sn=3,Cn=8;function Er(e){return e===this.v}function Sr(e,t){return e!=e?t==t:e!==t||e!==null&&typeof e=="object"||typeof e=="function"}function ia(e){return!Sr(e,this.v)}function oa(e){throw new Error("https://svelte.dev/e/lifecycle_outside_component")}function sa(){throw new Error("https://svelte.dev/e/async_derived_orphan")}function la(e){throw new Error("https://svelte.dev/e/effect_in_teardown")}function M(){throw new Error("https://svelte.dev/e/effect_in_unowned_derived")}function _t(e){throw new Error("https://svelte.dev/e/effect_orphan")}function Lt(){throw new Error("https://svelte.dev/e/effect_update_depth_exceeded")}function Nt(){throw new Error("https://svelte.dev/e/hydration_failed")}function An(){throw new Error("https://svelte.dev/e/state_descriptors_fixed")}function nr(){throw new Error("https://svelte.dev/e/state_prototype_fixed")}function cn(){throw new Error("https://svelte.dev/e/state_unsafe_mutation")}function Cr(){throw new Error("https://svelte.dev/e/svelte_boundary_reset_onerror")}let Js=!1;const Zs=1,Xs=2,Ma="[",Gi="[!",Yi="[?",Wi="]",Dn={},Le=Symbol("uninitialized"),Ji="http://www.w3.org/1999/xhtml",Qs="http://www.w3.org/2000/svg",el="http://www.w3.org/1998/Math/MathML",tl="@attach";let We=null;function rr(e){We=e}function un(e,t=!1,n){We={p:We,i:!1,c:null,e:null,s:e,x:null,r:H,l:null}}function fn(e){var t=We,n=t.e;if(n!==null){t.e=null;for(var r of n)Lo(r)}return e!==void 0&&(t.x=e),t.i=!0,We=t.p,ja(e)}function ja(e={}){return T(e,xr,{value:!0}),e}function Zi(){return!0}let Fn=[];function Xi(){var e=Fn;Fn=[],ke(e)}function Kt(e){if(Fn.length===0&&!Ir){var t=Fn;queueMicrotask(()=>{t===Fn&&Xi()})}Fn.push(e)}function nl(){for(;Fn.length>0;)Xi()}function rl(){console.warn("https://svelte.dev/e/derived_inert")}function Ar(e){console.warn("https://svelte.dev/e/hydration_mismatch")}function al(){console.warn("https://svelte.dev/e/select_multiple_invalid_value")}function il(){console.warn("https://svelte.dev/e/svelte_boundary_reset_noop")}let U=!1;function qt(e){U=e}let z;function tt(e){if(e===null)throw Ar(),Dn;return z=e}function Un(){return tt(Yt(z))}function Ne(e){if(U){if(Yt(z)!==null)throw Ar(),Dn;z=e}}function Da(e=1){if(U){for(var t=e,n=z;t--;)n=Yt(n);z=n}}function Fa(e=!0){for(var t=0,n=z;;){if(n.nodeType===Cn){var r=n.data;if(r===Wi){if(t===0)return n;t-=1}else(r===Ma||r===Gi||r[0]==="["&&!isNaN(Number(r.slice(1))))&&(t+=1)}var a=Yt(n);e&&n.remove(),n=a}}function Qi(e){if(!e||e.nodeType!==Cn)throw Ar(),Dn;return e.data}function dn(e){if(typeof e!="object"||e===null||ln in e||xr in e)return e;const t=ae(e);if(t!==ge&&t!==Ue)return e;var n=new Map,r=k(e),a=Y(0),o=zn,l=s=>{if(zn===o)return s();var f=G,u=zn;xt(null),Ao(o);var h=s();return xt(f),Ao(u),h};return r&&n.set("length",Y(e.length)),new Proxy(e,{defineProperty(s,f,u){(!("value"in u)||u.configurable===!1||u.enumerable===!1||u.writable===!1)&&An();var h=n.get(f);return h===void 0?l(()=>{var m=Y(u.value);return n.set(f,m),m}):A(h,u.value,!0),!0},deleteProperty(s,f){var u=n.get(f);if(u===void 0){if(f in s){const h=l(()=>Y(Le));n.set(f,h),Or(a)}}else A(u,Le),Or(a);return!0},get(s,f,u){var p;if(f===ln)return e;var h=n.get(f),m=f in s;if(h===void 0&&(!m||(p=pe(s,f))!=null&&p.writable)&&(h=l(()=>{var b=dn(m?s[f]:Le),w=Y(b);return w}),n.set(f,h)),h!==void 0){var g=i(h);return g===Le?void 0:g}return Reflect.get(s,f,u)},getOwnPropertyDescriptor(s,f){var u=Reflect.getOwnPropertyDescriptor(s,f);if(u&&"value"in u){var h=n.get(f);h&&(u.value=i(h))}else if(u===void 0){var m=n.get(f),g=m==null?void 0:m.v;if(m!==void 0&&g!==Le)return{enumerable:!0,configurable:!0,value:g,writable:!0}}return u},has(s,f){var g;if(f===ln)return!0;var u=n.get(f),h=u!==void 0&&u.v!==Le||Reflect.has(s,f);if(u!==void 0||H!==null&&(!h||(g=pe(s,f))!=null&&g.writable)){u===void 0&&(u=l(()=>{var p=h?dn(s[f]):Le,b=Y(p);return b}),n.set(f,u));var m=i(u);if(m===Le)return!1}return h},set(s,f,u,h){var Ae;var m=n.get(f),g=f in s;if(r&&f==="length")for(var p=u;p<m.v;p+=1){var b=n.get(p+"");b!==void 0?A(b,Le):p in s&&(b=l(()=>Y(Le)),n.set(p+"",b))}if(m===void 0)(!g||(Ae=pe(s,f))!=null&&Ae.writable)&&(m=l(()=>Y(void 0)),A(m,dn(u)),n.set(f,m));else{g=m.v!==Le;var w=l(()=>dn(u));A(m,w)}var V=Reflect.getOwnPropertyDescriptor(s,f);if(V!=null&&V.set&&V.set.call(h,u),!g){if(r&&typeof f=="string"){var j=n.get("length"),X=Number(f);Number.isInteger(X)&&X>=j.v&&A(j,X+1)}Or(a)}return!0},ownKeys(s){i(a);var f=Reflect.ownKeys(s).filter(m=>{var g=n.get(m);return g===void 0||g.v!==Le});for(var[u,h]of n)h.v!==Le&&!(u in s)&&f.push(u);return f},setPrototypeOf(){nr()}})}function eo(e){try{if(e!==null&&typeof e=="object"&&ln in e)return e[ln]}catch{}return e}function to(e,t){return Object.is(eo(e),eo(t))}var Hn,Ua,no,ro,ao;function Ha(){if(Hn===void 0){Hn=window,Ua=document,no=/Firefox/.test(navigator.userAgent);var e=Element.prototype,t=Node.prototype,n=Text.prototype;ro=pe(t,"firstChild").get,ao=pe(t,"nextSibling").get,ce(e)&&(e[xn]=void 0,e[er]=null,e[tr]=void 0,e.__e=void 0),ce(n)&&(n[Mn]=void 0)}}function Gt(e=""){return document.createTextNode(e)}function ct(e){return ro.call(e)}function Yt(e){return ao.call(e)}function He(e,t){if(!U)return ct(e);var n=ct(z);if(n===null)n=z.appendChild(Gt());else if(t&&n.nodeType!==Sn){var r=Gt();return n==null||n.before(r),tt(r),r}return t&&ca(n),tt(n),n}function ar(e,t=!1){if(!U){var n=ct(e);return n instanceof Comment&&n.data===""?Yt(n):n}if(t){if((z==null?void 0:z.nodeType)!==Sn){var r=Gt();return z==null||z.before(r),tt(r),r}ca(z)}return z}function ir(e,t=!1){if(!U)return ct(e);var n=He(e,t);return Ne(e),n}function ye(e,t=1,n=!1){let r=U?z:e;for(var a;t--;)a=r,r=Yt(r);if(!U)return r;if(n){if((r==null?void 0:r.nodeType)!==Sn){var o=Gt();return r===null?a==null||a.after(o):r.before(o),tt(o),o}ca(r)}return tt(r),r}function ol(e){e.textContent=""}function Va(e,t,n){return t==null||t===Ji?document.createElement(e):document.createElementNS(t,e)}function ca(e){if(e.nodeValue.length<65536)return;let t=e.nextSibling;for(;t!==null&&t.nodeType===Sn;)t.remove(),e.nodeValue+=t.nodeValue,t=e.nextSibling}function sl(e){var t=H;if(t===null)return G.f|=pt,e;if((t.f&zt)===0&&(t.f&st)===0)throw e;Wt(e,t)}function Wt(e,t){if(!(t!==null&&(t.f&Ye)!==0)){for(;t!==null;){if((t.f&lt)!==0&&(t.f&(Ye|It))===0){if((t.f&zt)===0)throw e;try{t.b.error(e);return}catch(n){e=n}}t=t.parent}throw e}}const ll=-7169;function Te(e,t){e.f=e.f&ll|t}function za(e){(e.f&Pe)!==0||e.deps===null?Te(e,oe):Te(e,Oe)}function io(e){if(e!==null)for(const t of e)(t.f&fe)===0||(t.f&sn)===0||(t.f^=sn,io(t.deps))}function oo(e,t,n){(e.f&me)!==0?t.add(e):(e.f&Oe)!==0&&n.add(e),io(e.deps),Te(e,oe)}function so(e,t,n){if(e==null)return t(void 0),Ie;const r=Mr(()=>e.subscribe(t,n));return r.unsubscribe?()=>r.unsubscribe():r}const or=[];function cl(e,t=Ie){let n=null;const r=new Set;function a(s){if(Sr(e,s)&&(e=s,n)){const f=!or.length;for(const u of r)u[1](),or.push(u,e);if(f){for(let u=0;u<or.length;u+=2)or[u][0](or[u+1]);or.length=0}}}function o(s){a(s(e))}function l(s,f=Ie){const u=[s,f];return r.add(u),r.size===1&&(n=t(a,o)||Ie),s(e),()=>{r.delete(u),r.size===0&&n&&(n(),n=null)}}return{set:a,update:o,subscribe:l}}function Tr(e){let t;return so(e,n=>t=n)(),t}let Ba=Symbol("unmounted");function lo(e,t,n){const r=n[t]??(n[t]={store:null,source:xo(void 0),unsubscribe:Ie});if(r.store!==e&&!(Ba in n))if(r.unsubscribe(),r.store=e??null,e==null)r.source.v=void 0,r.unsubscribe=Ie;else{var a=!0;r.unsubscribe=so(e,o=>{a?r.source.v=o:A(r.source,o)}),a=!1}return e&&Ba in n?Tr(e):i(r.source)}function ul(){const e={};function t(){pa(()=>{for(var n in e)e[n].unsubscribe();T(e,Ba,{enumerable:!1,value:!0})})}return[e,t]}function fl(e,t){if(t){const n=document.body;e.autofocus=!0,Kt(()=>{document.activeElement===n&&e.focus()})}}let co=!1;function uo(){co||(co=!0,document.addEventListener("reset",e=>{Promise.resolve().then(()=>{var t;if(!e.defaultPrevented)for(const n of e.target.elements)(t=n[jn])==null||t.call(n)})},{capture:!0}))}function sr(e){var t=G,n=H;xt(null),Zt(null);try{return e()}finally{xt(t),Zt(n)}}function dl(e,t,n,r=n){e.addEventListener(t,()=>sr(n));const a=e[jn];a?e[jn]=()=>{a(),r(!0)}:e[jn]=()=>r(!0),uo()}function fo(e,t,n,r){const a=Ka;var o=e.filter(p=>!p.settled),l=t.map(a);if(n.length===0&&o.length===0){r(l);return}var s=H,f=hl(),u=o.length===1?o[0].promise:o.length>1?Promise.all(o.map(p=>p.promise)):null;function h(p){if((s.f&Ye)===0){f();try{r([...l,...p])}catch(b){Wt(b,s)}ua()}}var m=ho();if(n.length===0){u.then(()=>h([])).finally(m);return}function g(){Promise.all(n.map(p=>vl(p))).then(h).catch(p=>Wt(p,s)).finally(m)}u?u.then(()=>{f(),g(),ua()}):g()}function hl(){var e=H,t=G,n=We,r=R;return function(o=!0){Zt(e),xt(t),rr(n),o&&(e.f&Ye)===0&&(r==null||r.activate(),r==null||r.apply())}}function ua(e=!0){Zt(null),xt(null),rr(null),e&&(R==null||R.deactivate())}function ho(){var e=H,t=e.b,n=R,r=!!(t!=null&&t.is_rendered());return t==null||t.update_pending_count(1,n),n.increment(r,e),()=>{t==null||t.update_pending_count(-1,n),n.decrement(r,e)}}function Ka(e){var t=fe|me;return H!==null&&(H.f|=Bt),{ctx:We,deps:null,effects:null,equals:Er,f:t,fn:e,reactions:null,rv:0,v:Le,wv:0,parent:H,ac:null}}const $r=Symbol("obsolete");function vl(e,t,n){let r=H;r===null&&sa();var a=void 0,o=Pr(Le),l=!G,s=new Set;return Cl(()=>{var p,b;var f=H,u=q();a=u.promise;try{Promise.resolve(e()).then(u.resolve,w=>{w!==kn&&u.reject(w)}).finally(ua)}catch(w){u.reject(w),ua()}var h=R;if(l){if((f.f&zt)!==0)var m=ho();if((p=r.b)!=null&&p.is_rendered())(b=h.async_deriveds.get(f))==null||b.reject($r);else for(const w of s.values())w.reject($r);s.add(u),h.async_deriveds.set(f,u)}const g=(w,V=void 0)=>{m==null||m(),s.delete(u),V!==$r&&(h.activate(),V?(o.f|=pt,ha(o,V)):((o.f&pt)!==0&&(o.f^=pt),ha(o,w)),h.deactivate())};u.promise.then(g,w=>g(null,w||"unknown"))}),pa(()=>{for(const f of s)f.reject($r)}),new Promise(f=>{function u(h){function m(){h===a?f(o):u(a)}h.then(m,m)}u(a)})}function nt(e){const t=Ka(e);return So(t),t}function pl(e){var t=e.effects;if(t!==null){e.effects=null;for(var n=0;n<t.length;n+=1)qe(t[n])}}function qa(e){var t,n=H,r=e.parent;if(!hn&&r!==null&&e.v!==Le&&(r.f&(Ye|Be))!==0)return rl(),e.v;Zt(r);try{e.f&=~sn,pl(e),t=Ro(e)}finally{Zt(n)}return t}function vo(e){var t=qa(e);if(!e.equals(t)&&(e.wv=To(),(!(R!=null&&R.is_fork)||e.deps===null)&&(R!==null?(R.capture(e,t,!0),Rr==null||Rr.capture(e,t,!0)):e.v=t,e.deps===null))){Te(e,oe);return}hn||(Ke!==null?(Xa()||R!=null&&R.is_fork)&&Ke.set(e,t):za(e))}function gl(e){var t;if(e.effects!==null)for(const n of e.effects)(n.teardown||n.ac)&&((t=n.teardown)==null||t.call(n),n.ac!==null&&sr(()=>{n.ac.abort(kn),n.ac=null}),n.fn!==null&&(n.teardown=Ie),Nr(n,0),ei(n))}function po(e){if(e.effects!==null)for(const t of e.effects)t.teardown&&t.fn!==null&&ur(t)}let Ga=null,lr=null,R=null,Rr=null,Ke=null,Ya=null,Ir=!1,Wa=!1,cr=null,fa=null;var go=0;let ml=1;const Sa=class Sa{constructor(){D(this,se);N(this,"id",ml++);D(this,fr,!1);N(this,"linked",!0);D(this,In,null);D(this,qn,null);N(this,"async_deriveds",new Map);N(this,"current",new Map);N(this,"previous",new Map);D(this,dr,new Set);D(this,hr,new Set);D(this,vr,0);D(this,vn,new Map);D(this,pr,null);D(this,dt,[]);D(this,Hr,[]);D(this,pn,new Set);D(this,Ft,new Set);D(this,tn,new Map);D(this,gr,new Set);N(this,"is_fork",!1);D(this,Gn,!1);lr===null?Ga=lr=this:(O(lr,qn,this),O(this,In,lr)),lr=this}skip_effect(t){d(this,tn).has(t)||d(this,tn).set(t,{d:[],m:[]}),d(this,gr).delete(t)}unskip_effect(t,n=r=>this.schedule(r)){var r=d(this,tn).get(t);if(r){d(this,tn).delete(t);for(var a of r.d)Te(a,me),n(a);for(a of r.m)Te(a,Oe),n(a)}d(this,gr).add(t)}capture(t,n,r=!1){t.v!==Le&&!this.previous.has(t)&&this.previous.set(t,t.v),(t.f&pt)===0&&(this.current.set(t,[n,r]),Ke==null||Ke.set(t,n)),this.is_fork||(t.v=n)}activate(){R=this}deactivate(){R=null,Ke=null}flush(){try{Wa=!0,R=this,K(this,se,ta).call(this)}finally{go=0,Ya=null,cr=null,fa=null,Wa=!1,R=null,Ke=null,Jt.clear()}}discard(){var t;for(const n of d(this,hr))n(this);d(this,hr).clear();for(const n of this.async_deriveds.values())n.reject($r);K(this,se,na).call(this),(t=d(this,pr))==null||t.resolve()}register_created_effect(t){d(this,Hr).push(t)}increment(t,n){if(O(this,vr,d(this,vr)+1),t){let r=d(this,vn).get(n)??0;d(this,vn).set(n,r+1)}}decrement(t,n){if(O(this,vr,d(this,vr)-1),t){let r=d(this,vn).get(n)??0;r===1?d(this,vn).delete(n):d(this,vn).set(n,r-1)}d(this,Gn)||(O(this,Gn,!0),Kt(()=>{O(this,Gn,!1),this.linked&&this.flush()}))}transfer_effects(t,n){for(const r of t)d(this,pn).add(r);for(const r of n)d(this,Ft).add(r);t.clear(),n.clear()}oncommit(t){d(this,dr).add(t)}ondiscard(t){d(this,hr).add(t)}settled(){return(d(this,pr)??O(this,pr,q())).promise}static ensure(){if(R===null){const t=R=new Sa;!Wa&&!Ir&&Kt(()=>{d(t,fr)||t.flush()})}return R}apply(){{Ke=null;return}}schedule(t){var a;if(Ya=t,(a=t.b)!=null&&a.is_pending&&(t.f&(st|Ee|Rt))!==0&&(t.f&zt)===0){t.b.defer_effect(t);return}for(var n=t;n.parent!==null;){n=n.parent;var r=n.f;if(cr!==null&&n===H&&(G===null||(G.f&fe)===0))return;if((r&(ze|Se))!==0){if((r&oe)===0)return;n.f^=oe}}d(this,dt).push(n)}};fr=new WeakMap,In=new WeakMap,qn=new WeakMap,dr=new WeakMap,hr=new WeakMap,vr=new WeakMap,vn=new WeakMap,pr=new WeakMap,dt=new WeakMap,Hr=new WeakMap,pn=new WeakMap,Ft=new WeakMap,tn=new WeakMap,gr=new WeakMap,Gn=new WeakMap,se=new WeakSet,Hi=function(){if(this.is_fork)return!0;for(const r of d(this,vn).keys()){for(var t=r,n=!1;t.parent!==null;){if(d(this,tn).has(t)){n=!0;break}t=t.parent}if(!n)return!0}return!1},ta=function(){var f,u,h,m;O(this,fr,!0),go++>1e3&&(K(this,se,na).call(this),bl());for(const g of d(this,pn))d(this,Ft).delete(g),Te(g,me),this.schedule(g);for(const g of d(this,Ft))Te(g,Oe),this.schedule(g);const t=d(this,dt);O(this,dt,[]),this.apply();var n=cr=[],r=[],a=fa=[];for(const g of t)try{K(this,se,Vi).call(this,g,n,r)}catch(p){throw yo(g),K(this,se,Hi).call(this)||this.discard(),p}if(R=null,a.length>0){var o=Sa.ensure();for(const g of a)o.schedule(g)}if(cr=null,fa=null,K(this,se,Hi).call(this)){K(this,se,_r).call(this,r),K(this,se,_r).call(this,n);for(const[g,p]of d(this,tn))wo(g,p);a.length>0&&K(f=R,se,ta).call(f);return}const l=K(this,se,Ks).call(this);if(l){K(this,se,_r).call(this,r),K(this,se,_r).call(this,n),K(u=l,se,qs).call(u,this);return}d(this,pn).clear(),d(this,Ft).clear();for(const g of d(this,dr))g(this);d(this,dr).clear(),Rr=this,mo(r),mo(n),Rr=null,(h=d(this,pr))==null||h.resolve();var s=R;if(d(this,vr)===0&&(d(this,dt).length===0||s!==null)&&K(this,se,na).call(this),d(this,dt).length>0)if(s!==null){const g=s;d(g,dt).push(...d(this,dt).filter(p=>!d(g,dt).includes(p)))}else s=this;s!==null&&(Jt.clear(),K(m=s,se,ta).call(m))},Vi=function(t,n,r){t.f^=oe;for(var a=t.first;a!==null;){var o=a.f,l=(o&(Se|ze))!==0,s=l&&(o&oe)!==0,f=s||(o&Be)!==0||d(this,tn).has(a);if(!f&&a.fn!==null){l?a.f^=oe:(o&st)!==0?n.push(a):Lr(a)&&((o&$e)!==0&&d(this,Ft).add(a),ur(a));var u=a.first;if(u!==null){a=u;continue}}for(;a!==null;){var h=a.next;if(h!==null){a=h;break}a=a.parent}}},Ks=function(){for(var t=d(this,In);t!==null;){if(!t.is_fork){for(const[n,[,r]]of this.current)if(t.current.has(n)&&!r)return t}t=d(t,In)}return null},qs=function(t){var r;for(const[a,o]of t.current)!this.previous.has(a)&&t.previous.has(a)&&this.previous.set(a,t.previous.get(a)),this.current.set(a,o);for(const[a,o]of t.async_deriveds){const l=this.async_deriveds.get(a);l&&o.promise.then(l.resolve).catch(l.reject)}t.async_deriveds.clear(),this.transfer_effects(d(t,pn),d(t,Ft));const n=a=>{var o=a.reactions;if(o!==null&&!((a.f&fe)!==0&&(a.f&(me|Oe))===0))for(const f of o){var l=f.f;if((l&fe)!==0)n(f);else{var s=f;l&(_n|$e)&&!this.async_deriveds.has(s)&&(d(this,Ft).delete(s),Te(s,me),this.schedule(s))}}};for(const a of this.current.keys())n(a);this.oncommit(()=>t.discard()),K(r=t,se,na).call(r),R=this,K(this,se,ta).call(this)},_r=function(t){for(var n=0;n<t.length;n+=1)oo(t[n],d(this,pn),d(this,Ft))},ef=function(){var m;for(let g=Ga;g!==null;g=d(g,qn)){var t=g.id<this.id,n=[];for(const[p,[b,w]]of this.current){if(g.current.has(p)){var r=g.current.get(p)[0];if(t&&b!==r)g.current.set(p,[b,w]);else continue}n.push(p)}if(t)for(const[p,b]of this.async_deriveds){const w=g.async_deriveds.get(p);w&&b.promise.then(w.resolve).catch(w.reject)}var a=[...g.current.keys()].filter(p=>!g.current.get(p)[1]);if(!(!d(g,fr)||a.length===0)){var o=a.filter(p=>!this.current.has(p));if(o.length===0)t&&g.discard();else if(n.length>0){if(t)for(const p of d(this,gr))g.unskip_effect(p,b=>{var w;(b.f&($e|_n))!==0?g.schedule(b):K(w=g,se,_r).call(w,[b])});g.activate();var l=new Set,s=new Map;for(var f of n)bo(f,o,l,s);s=new Map;var u=[...g.current].filter(([p,b])=>{const w=this.current.get(p);return w?w[0]!==b[0]||w[1]!==b[1]:!0}).map(([p])=>p);if(u.length>0)for(const p of d(this,Hr))(p.f&(Ye|Be|Ot))===0&&Ja(p,u,s)&&((p.f&(_n|$e))!==0?(Te(p,me),g.schedule(p)):d(g,pn).add(p));if(d(g,dt).length>0&&!d(g,Gn)){g.apply();for(var h of d(g,dt))K(m=g,se,Vi).call(m,h,[],[]);O(g,dt,[])}g.deactivate()}}}},na=function(){if(this.linked){var t=d(this,In),n=d(this,qn);t===null?Ga=n:O(t,qn,n),n===null?lr=t:O(n,In,t),this.linked=!1}};let Tn=Sa;function de(e){var t=Ir;Ir=!0;try{for(var n;;){if(nl(),R===null)return n;R.flush()}}finally{Ir=t}}function bl(){try{Lt()}catch(e){Wt(e,Ya)}}let Mt=null;function mo(e){var t=e.length;if(t!==0){for(var n=0;n<t;){var r=e[n++];if((r.f&(Ye|Be))===0&&Lr(r)&&(Mt=new Set,ur(r),r.deps===null&&r.first===null&&r.nodes===null&&r.teardown===null&&r.ac===null&&Do(r),(Mt==null?void 0:Mt.size)>0)){Jt.clear();for(const a of Mt){if((a.f&(Ye|Be))!==0)continue;const o=[a];let l=a.parent;for(;l!==null;)Mt.has(l)&&(Mt.delete(l),o.push(l)),l=l.parent;for(let s=o.length-1;s>=0;s--){const f=o[s];(f.f&(Ye|Be))===0&&ur(f)}}Mt.clear()}}Mt=null}}function bo(e,t,n,r){if(!n.has(e)&&(n.add(e),e.reactions!==null))for(const a of e.reactions){const o=a.f;(o&fe)!==0?bo(a,t,n,r):(o&(_n|$e))!==0&&(o&me)===0&&Ja(a,t,r)&&(Te(a,me),Za(a))}}function Ja(e,t,n){const r=n.get(e);if(r!==void 0)return r;if(e.deps!==null)for(const a of e.deps){if(Z.call(t,a))return!0;if((a.f&fe)!==0&&Ja(a,t,n))return n.set(a,!0),!0}return n.set(e,!1),!1}function Za(e){R.schedule(e)}function wo(e,t){if(!((e.f&Se)!==0&&(e.f&oe)!==0)){(e.f&me)!==0?t.d.push(e):(e.f&Oe)!==0&&t.m.push(e),Te(e,oe);for(var n=e.first;n!==null;)wo(n,t),n=n.next}}function yo(e){Te(e,oe);for(var t=e.first;t!==null;)yo(t),t=t.next}let da=new Set;const Jt=new Map;let _o=!1;function Pr(e,t){var n={f:0,v:e,reactions:null,equals:Er,rv:0,wv:0};return n}function Y(e,t){const n=Pr(e);return So(n),n}function xo(e,t=!1,n=!0){const r=Pr(e);return t||(r.equals=ia),r}function A(e,t,n=!1){G!==null&&(!jt||(G.f&Ot)!==0)&&Zi()&&(G.f&(fe|$e|_n|Ot))!==0&&(Xt===null||!Xt.has(e))&&cn();let r=n?dn(t):t;return ha(e,r,fa)}function ha(e,t,n=null){if(!e.equals(t)){hn?Jt.set(e,t):Jt.has(e)||Jt.set(e,e.v);var r=Tn.ensure();if(r.capture(e,t),(e.f&fe)!==0){const a=e;(e.f&me)!==0&&qa(a),Ke===null&&za(a)}e.wv=To(),ko(e,me,n),H!==null&&(H.f&oe)!==0&&(H.f&(Se|ze))===0&&(kt===null?yl([e]):kt.push(e)),!r.is_fork&&da.size>0&&!_o&&wl()}return t}function wl(){_o=!1;for(const e of da){(e.f&oe)!==0&&Te(e,Oe);let t;try{t=Lr(e)}catch{t=!0}t&&ur(e)}da.clear()}function Or(e){A(e,e.v+1)}function ko(e,t,n){var r=e.reactions;if(r!==null)for(var a=r.length,o=0;o<a;o++){var l=r[o],s=l.f,f=(s&me)===0;if(f&&Te(l,t),(s&Ot)!==0)da.add(l);else if((s&fe)!==0){var u=l;Ke==null||Ke.delete(u),(s&sn)===0&&(s&Pe&&(H===null||(H.f&yn)===0)&&(l.f|=sn),ko(u,Oe,n))}else if(f){var h=l;(s&$e)!==0&&Mt!==null&&Mt.add(h),n!==null?n.push(h):Za(h)}}}let va=!1,hn=!1;function Eo(e){hn=e}let G=null,jt=!1;function xt(e){G=e}let H=null;function Zt(e){H=e}let Xt=null;function So(e){G!==null&&(Xt??(Xt=new Set)).add(e)}let ut=null,gt=0,kt=null;function yl(e){kt=e}let Co=1,Vn=0,zn=Vn;function Ao(e){zn=e}function To(){return++Co}function Lr(e){var t=e.f;if((t&me)!==0)return!0;if(t&fe&&(e.f&=~sn),(t&Oe)!==0){for(var n=e.deps,r=n.length,a=0;a<r;a++){var o=n[a];if(Lr(o)&&vo(o),o.wv>e.wv)return!0}(t&Pe)!==0&&Ke===null&&Te(e,oe)}return!1}function $o(e,t,n=!0){var r=e.reactions;if(r!==null&&!(Xt!==null&&Xt.has(e)))for(var a=0;a<r.length;a++){var o=r[a];(o.f&fe)!==0?$o(o,t,!1):t===o&&(n?Te(o,me):(o.f&oe)!==0&&Te(o,Oe),Za(o))}}function Ro(e){var t=ut,n=gt,r=kt,a=G,o=Xt,l=We,s=jt,f=zn,u=e.f;ut=null,gt=0,kt=null,G=(u&(Se|ze))===0?e:null,Xt=null,rr(e.ctx),jt=!1,zn=++Vn,e.ac!==null&&(sr(()=>{e.ac.abort(kn)}),e.ac=null);try{e.f|=yn;var h=e.fn,m=h();e.f|=zt;var g=Io(e);if(Zi()&&kt!==null&&!jt&&g!==null&&(e.f&(fe|Oe|me))===0)for(var p=0;p<kt.length;p++)$o(kt[p],e);if(a!==null&&a!==e){if(Vn++,a.deps!==null)for(let b=0;b<n;b+=1)a.deps[b].rv=Vn;if(t!==null)for(const b of t)b.rv=Vn;kt!==null&&(r===null?r=kt:r.push(...kt))}return(e.f&pt)!==0&&(e.f^=pt),m}catch(b){return Io(e),sl(b)}finally{e.f^=yn,ut=t,gt=n,kt=r,G=a,Xt=o,rr(l),jt=s,zn=f}}function Io(e){var a;var t=e.deps,n=R==null?void 0:R.is_fork;if(ut!==null){var r;if(n||Nr(e,gt),t!==null&&gt>0)for(t.length=gt+ut.length,r=0;r<ut.length;r++)t[gt+r]=ut[r];else e.deps=t=ut;if(Xa()&&(e.f&Pe)!==0)for(r=gt;r<t.length;r++)((a=t[r]).reactions??(a.reactions=[])).push(e)}else!n&&t!==null&&gt<t.length&&(Nr(e,gt),t.length=gt);return t}function _l(e,t){let n=t.reactions;if(n!==null){var r=I.call(n,e);if(r!==-1){var a=n.length-1;a===0?n=t.reactions=null:(n[r]=n[a],n.pop())}}if(n===null&&(t.f&fe)!==0&&(ut===null||!Z.call(ut,t))){var o=t;(o.f&Pe)!==0&&(o.f^=Pe,o.f&=~sn),o.v!==Le&&za(o),o.ac!==null&&sr(()=>{o.ac.abort(kn),o.ac=null,Te(o,me)}),gl(o),Nr(o,0)}}function Nr(e,t){var n=e.deps;if(n!==null)for(var r=t;r<n.length;r++)_l(e,n[r])}function ur(e){var t=e.f;if((t&Ye)===0){Te(e,oe);var n=H,r=va;H=e,va=(t&(Se|ze))===0;try{(t&($e|Rt))!==0?Al(e):ei(e),Mo(e);var a=Ro(e);e.teardown=typeof a=="function"?a:null,e.wv=Co;var o;E&&Js&&(e.f&me)!==0&&e.deps}finally{va=r,H=n}}}async function Bn(){await Promise.resolve(),de()}function i(e){var t=e.f,n=(t&fe)!==0;if(G!==null&&!jt){var r=H!==null&&(H.f&Ye)!==0;if(!r&&(Xt===null||!Xt.has(e))){var a=G.deps;if((G.f&yn)!==0)e.rv<Vn&&(e.rv=Vn,ut===null&&a!==null&&a[gt]===e?gt++:ut===null?ut=[e]:ut.push(e));else{G.deps??(G.deps=[]),Z.call(G.deps,e)||G.deps.push(e);var o=e.reactions;o===null?e.reactions=[G]:Z.call(o,G)||o.push(G)}}}if(hn&&Jt.has(e))return Jt.get(e);if(n){var l=e;if(hn){var s=l.v;return((l.f&oe)===0&&l.reactions!==null||Oo(l))&&(s=qa(l)),Jt.set(l,s),s}var f=(l.f&Pe)===0&&!jt&&G!==null&&(va||(G.f&Pe)!==0),u=(l.f&zt)===0;Lr(l)&&(f&&(l.f|=Pe),vo(l)),f&&!u&&(po(l),Po(l))}if(Ke!=null&&Ke.has(e))return Ke.get(e);if((e.f&pt)!==0)throw e.v;return e.v}function Po(e){if(e.f|=Pe,e.deps!==null)for(const t of e.deps)(t.reactions??(t.reactions=[])).push(e),(t.f&fe)!==0&&(t.f&Pe)===0&&(po(t),Po(t))}function Oo(e){if(e.v===Le)return!0;if(e.deps===null)return!1;for(const t of e.deps)if(Jt.has(t)||(t.f&fe)!==0&&Oo(t))return!0;return!1}function Mr(e){var t=jt;try{return jt=!0,e()}finally{jt=t}}function xl(e){H===null&&(G===null&&_t(),M()),hn&&la()}function kl(e,t){var n=t.last;n===null?t.last=t.first=e:(n.next=e,e.prev=n,t.last=e)}function Dt(e,t){var n=H;n!==null&&(n.f&Be)!==0&&(e|=Be);var r={ctx:We,deps:null,nodes:null,f:e|me|Pe,first:null,fn:t,last:null,next:null,parent:n,b:n&&n.b,prev:null,teardown:null,wv:0,ac:null};R==null||R.register_created_effect(r);var a=r;if((e&st)!==0)cr!==null?cr.push(r):Tn.ensure().schedule(r);else if(t!==null){try{ur(r)}catch(l){throw qe(r),l}a.deps===null&&a.teardown===null&&a.nodes===null&&a.first===a.last&&(a.f&Bt)===0&&(a=a.first,(e&$e)!==0&&(e&Pt)!==0&&a!==null&&(a.f|=Pt))}if(a!==null&&(a.parent=n,n!==null&&kl(a,n),G!==null&&(G.f&fe)!==0&&(e&ze)===0)){var o=G;(o.effects??(o.effects=[])).push(a)}return r}function Xa(){return G!==null&&!jt}function pa(e){const t=Dt(Ee,null);return Te(t,oe),t.teardown=e,t}function ft(e){xl();var t=H.f,n=!G&&(t&Se)!==0&&We!==null&&!We.i;if(n){var r=We;(r.e??(r.e=[])).push(e)}else return Lo(e)}function Lo(e){return Dt(st|Qn,e)}function El(e){Tn.ensure();const t=Dt(ze|Bt,e);return()=>{qe(t)}}function Sl(e){Tn.ensure();const t=Dt(ze|Bt,e);return(n={})=>new Promise(r=>{n.outro?Dr(t,()=>{qe(t),r(void 0)}):(qe(t),r(void 0))})}function Qa(e){return Dt(st,e)}function Cl(e){return Dt(_n|Bt,e)}function ga(e,t=0){return Dt(Ee|t,e)}function Je(e,t=[],n=[],r=[]){fo(r,t,n,a=>{Dt(Ee,()=>{e(...a.map(i))})})}function jr(e,t=0){var n=Dt($e|t,e);return n}function No(e,t=0){var n=Dt(Rt|t,e);return n}function Qt(e){return Dt(Se|Bt,e)}function Mo(e){var t=e.teardown;if(t!==null){const n=hn,r=G;Eo(!0),xt(null);try{t.call(null)}catch(a){Wt(a,e.parent)}finally{Eo(n),xt(r)}}}function ei(e,t=!1){var n=e.first;for(e.first=e.last=null;n!==null;){const a=n.ac;a!==null&&sr(()=>{a.abort(kn)});var r=n.next;(n.f&ze)!==0?n.parent=null:qe(n,t),n=r}}function Al(e){for(var t=e.first;t!==null;){var n=t.next;(t.f&Se)===0&&qe(t),t=n}}function qe(e,t=!0){var n=!1;(t||(e.f&Na)!==0)&&e.nodes!==null&&e.nodes.end!==null&&(jo(e.nodes.start,e.nodes.end),n=!0),e.f|=It,ei(e,t&&!n),Nr(e,0);var r=e.nodes&&e.nodes.t;if(r!==null)for(const o of r)o.stop();Mo(e),e.f^=It,e.f|=Ye;var a=e.parent;a!==null&&a.first!==null&&Do(e),e.next=e.prev=e.teardown=e.ctx=e.deps=e.fn=e.nodes=e.ac=e.b=null}function jo(e,t){for(;e!==null;){var n=e===t?null:Yt(e);e.remove(),e=n}}function Do(e){var t=e.parent,n=e.prev,r=e.next;n!==null&&(n.next=r),r!==null&&(r.prev=n),t!==null&&(t.first===e&&(t.first=r),t.last===e&&(t.last=n))}function Dr(e,t,n=!0){var r=[];e.f|=et,Fo(e,r,!0);var a=()=>{n&&qe(e),t&&t()},o=r.length;if(o>0){var l=()=>--o||a();for(var s of r)s.out(l)}else a()}function Fo(e,t,n){if((e.f&Be)===0){e.f^=Be;var r=e.nodes&&e.nodes.t;if(r!==null)for(const s of r)(s.is_global||n)&&t.push(s);for(var a=e.first;a!==null;){var o=a.next;if((a.f&ze)===0){var l=(a.f&Pt)!==0||(a.f&Se)!==0&&(e.f&$e)!==0;Fo(a,t,l?n:!1)}a=o}}}function Uo(e){e.f&=~et,Ho(e,!0)}function Ho(e,t){if((e.f&et)===0&&(e.f&Be)!==0){e.f^=Be,(e.f&oe)===0&&(Te(e,me),Tn.ensure().schedule(e));for(var n=e.first;n!==null;){var r=n.next,a=(n.f&Pt)!==0||(n.f&Se)!==0;Ho(n,a?t:!1),n=r}var o=e.nodes&&e.nodes.t;if(o!==null)for(const l of o)(l.is_global||t)&&l.in()}}function Vo(e,t){if(e.nodes)for(var n=e.nodes.start,r=e.nodes.end;n!==null;){var a=n===r?null:Yt(n);t.append(n),n=a}}function Tl(e){let t=0,n=Pr(0),r;return()=>{Xa()&&(i(n),ga(()=>(t===0&&(r=Mr(()=>e(()=>Or(n)))),t+=1,()=>{Kt(()=>{t-=1,t===0&&(r==null||r(),r=void 0,Or(n))})})))}}function zo(e){const t={get:n=>Tr(t.store)[n],set:(n,r)=>{typeof n=="string"?Object.assign(Tr(t.store),{[n]:r}):Object.assign(Tr(t.store),n),t.store.set(Tr(t.store))},store:cl(e)};return t}globalThis.$altcha=globalThis.$altcha||{algorithms:new Map,defaults:zo({}),i18n:zo({}),instances:new Set,plugins:new Set};const $l={ariaLinkLabel:"Altcha (official website)",cancel:"Cancel",enterCode:"Enter code",enterCodeAria:"Enter code you hear. Press Space to play audio.",enterCodeFromImage:"To proceed, please enter the code from the image below.",error:"Verification failed. Try again later.",expired:"Verification expired. Try again.",footer:'Protected by <a href="https://altcha.org/" target="_blank" rel="noopener" aria-label="Altcha (official website, opens in new tab)">ALTCHA</a>',getAudioChallenge:"Get an audio challenge",label:"I'm not a robot",loading:"Loading...",reload:"Reload",verify:"Verify",verificationRequired:"Verification required!",verified:"Verified",verifying:"Verifying...",waitAlert:"Verifying... please wait."};globalThis.$altcha.i18n.set("en",$l);const Rl="5";typeof window<"u"&&((xs=window.__svelte??(window.__svelte={})).v??(xs.v=new Set)).add(Rl);const Kn=Symbol("events"),Bo=new Set,ti=new Set;function Ko(e,t,n,r={}){function a(o){if(r.capture||ai.call(t,o),!o.cancelBubble)return sr(()=>n==null?void 0:n.call(this,o))}return e.startsWith("pointer")||e.startsWith("touch")||e==="wheel"?Kt(()=>{t.addEventListener(e,a,r)}):t.addEventListener(e,a,r),a}function je(e,t,n,r,a){var o={capture:r,passive:a},l=Ko(e,t,n,o);(t===document.body||t===window||t===document||t instanceof HTMLMediaElement)&&pa(()=>{t.removeEventListener(e,l,o)})}function ma(e,t,n){(t[Kn]??(t[Kn]={}))[e]=n}function ba(e){for(var t=0;t<e.length;t++)Bo.add(e[t]);for(var n of ti)n(e)}let ni=null,ri=!1;function ai(e){var w,V;var t=this,n=t.ownerDocument,r=e.type,a=((w=e.composedPath)==null?void 0:w.call(e))||[],o=a[0]||e.target;ni=e,ri||(ri=!0,setTimeout(()=>{ri=!1,ni=null}));var l=0,s=ni===e&&e[Kn];if(s){var f=a.indexOf(s);if(f!==-1&&(t===document||t===window)){e[Kn]=t;return}var u=a.indexOf(t);if(u===-1)return;f<=u&&(l=f)}if(o=a[l]||e.target,o!==t){T(e,"currentTarget",{configurable:!0,get(){return o||n}});var h=G,m=H;xt(null),Zt(null);try{for(var g,p=[];o!==null&&o!==t;){try{var b=(V=o[Kn])==null?void 0:V[r];b!=null&&(!o.disabled||e.target===o)&&b.call(o,e)}catch(j){g?p.push(j):g=j}if(e.cancelBubble)break;l++,o=l<a.length?a[l]:null}if(g){for(let j of p)queueMicrotask(()=>{throw j});throw g}}finally{e[Kn]=t,delete e.currentTarget,xt(h),Zt(m)}}}const ii=((ks=globalThis==null?void 0:globalThis.window)==null?void 0:ks.trustedTypes)&&globalThis.window.trustedTypes.createPolicy("svelte-trusted-html",{createHTML:e=>e});function Il(e){return(ii==null?void 0:ii.createHTML(e))??e}function qo(e){var t=Va("template");return t.innerHTML=Il(e.replaceAll("<!>","<!---->")),t.content}function mt(e,t){var n=H;n.nodes===null&&(n.nodes={start:e,end:t,a:null,t:null})}function Ce(e,t){var n=(t&Zs)!==0,r=(t&Xs)!==0,a,o=!e.startsWith("<!>");return()=>{if(U)return mt(z,null),z;a===void 0&&(a=qo(o?e:"<!>"+e),n||(a=ct(a)));var l=r||no?document.importNode(a,!0):a.cloneNode(!0);if(n){var s=ct(l),f=l.lastChild;mt(s,f)}else mt(l,l);return l}}function Pl(e,t,n="svg"){var r=!e.startsWith("<!>"),a=`<${n}>${r?e:"<!>"+e}</${n}>`,o;return()=>{if(U)return mt(z,null),z;if(!o){var l=qo(a),s=ct(l);o=ct(s)}var f=o.cloneNode(!0);return mt(f,f),f}}function oi(e,t){return Pl(e,t,"svg")}function wa(e=""){if(!U){var t=Gt(e+"");return mt(t,t),t}var n=z;return n.nodeType!==Sn?(n.before(n=Gt()),tt(n)):ca(n),mt(n,n),n}function Go(){if(U)return mt(z,null),z;var e=document.createDocumentFragment(),t=document.createComment(""),n=Gt();return e.append(t,n),mt(t,n),e}function W(e,t){if(U){var n=H;((n.f&zt)===0||n.nodes.end===null)&&(n.nodes.end=z),Un();return}e!==null&&e.before(t)}function Ol(e){return e.endsWith("capture")&&e!=="gotpointercapture"&&e!=="lostpointercapture"}const Ll=["beforeinput","click","change","dblclick","contextmenu","focusin","focusout","input","keydown","keyup","mousedown","mousemove","mouseout","mouseover","mouseup","pointerdown","pointermove","pointerout","pointerover","pointerup","touchend","touchmove","touchstart"];function Nl(e){return Ll.includes(e)}const Ml={formnovalidate:"formNoValidate",ismap:"isMap",nomodule:"noModule",playsinline:"playsInline",readonly:"readOnly",defaultvalue:"defaultValue",defaultchecked:"defaultChecked",srcobject:"srcObject",novalidate:"noValidate",allowfullscreen:"allowFullscreen",disablepictureinpicture:"disablePictureInPicture",disableremoteplayback:"disableRemotePlayback"};function jl(e){return e=e.toLowerCase(),Ml[e]??e}const Dl=["touchstart","touchmove"];function Fl(e){return Dl.includes(e)}var Ul=Pt|Bt;function Hl(e,t,n,r){new Vl(e,t,n,r)}class Vl{constructor(t,n,r,a){D(this,le);N(this,"parent");N(this,"is_pending",!1);N(this,"transform_error");D(this,bt);D(this,Vr,U?z:null);D(this,Et);D(this,Yn);D(this,rt);D(this,wt,null);D(this,at,null);D(this,yt,null);D(this,nn,null);D(this,Wn,0);D(this,Pn,0);D(this,mr,!1);D(this,zr,new Set);D(this,Br,new Set);D(this,gn,null);D(this,Ca,Tl(()=>(O(this,gn,Pr(d(this,Wn))),()=>{O(this,gn,null)})));var o;O(this,bt,t),O(this,Et,n),O(this,Yn,l=>{var s=H;s.b=this,s.f|=lt,r(l)}),this.parent=H.b,this.transform_error=a??((o=this.parent)==null?void 0:o.transform_error)??(l=>l),O(this,rt,jr(()=>{if(U){const l=d(this,Vr);Un();const s=l.data===Gi;if(l.data.startsWith(Yi)){const u=JSON.parse(l.data.slice(Yi.length));K(this,le,Ys).call(this,u)}else s?K(this,le,Ws).call(this):K(this,le,Gs).call(this)}else K(this,le,Bi).call(this)},Ul)),U&&O(this,bt,z)}defer_effect(t){oo(t,d(this,zr),d(this,Br))}is_rendered(){return!this.is_pending&&(!this.parent||this.parent.is_rendered())}has_pending_snippet(){return!!d(this,Et).pending}update_pending_count(t,n){K(this,le,Ki).call(this,t,n),O(this,Wn,d(this,Wn)+t),!(!d(this,gn)||d(this,mr))&&(O(this,mr,!0),Kt(()=>{O(this,mr,!1),d(this,gn)&&ha(d(this,gn),d(this,Wn))}))}get_effect_pending(){return d(this,Ca).call(this),i(d(this,gn))}error(t){if(!d(this,Et).onerror&&!d(this,Et).failed)throw t;R!=null&&R.is_fork?(d(this,wt)&&R.skip_effect(d(this,wt)),d(this,at)&&R.skip_effect(d(this,at)),d(this,yt)&&R.skip_effect(d(this,yt)),R.oncommit(()=>{K(this,le,qi).call(this,t)})):K(this,le,qi).call(this,t)}}bt=new WeakMap,Vr=new WeakMap,Et=new WeakMap,Yn=new WeakMap,rt=new WeakMap,wt=new WeakMap,at=new WeakMap,yt=new WeakMap,nn=new WeakMap,Wn=new WeakMap,Pn=new WeakMap,mr=new WeakMap,zr=new WeakMap,Br=new WeakMap,gn=new WeakMap,Ca=new WeakMap,le=new WeakSet,Gs=function(){try{O(this,wt,Qt(()=>d(this,Yn).call(this,d(this,bt))))}catch(t){this.error(t)}},Ys=function(t){const n=d(this,Et).failed,{reset:r,invoke_onerror:a}=K(this,le,zi).call(this,t);Kt(a),n&&O(this,yt,Qt(()=>{n(d(this,bt),()=>t,()=>r)}))},zi=function(t){var n=!1,r=!1;const a=()=>{if(n){il();return}n=!0,r&&Cr(),d(this,yt)!==null&&Dr(d(this,yt),()=>{O(this,yt,null)}),K(this,le,Oa).call(this,()=>{K(this,le,Bi).call(this)})};return{reset:a,invoke_onerror:()=>{var l,s;try{r=!0,(s=(l=d(this,Et)).onerror)==null||s.call(l,t,a),r=!1}catch(f){Wt(f,d(this,rt)&&d(this,rt).parent)}}}},Ws=function(){const t=d(this,Et).pending;t&&(this.is_pending=!0,O(this,at,Qt(()=>t(d(this,bt)))),Kt(()=>{var n=O(this,nn,document.createDocumentFragment()),r=Gt(),a=!1;if(n.append(r),O(this,wt,K(this,le,Oa).call(this,()=>{try{return Qt(()=>d(this,Yn).call(this,r))}catch(o){try{this.error(o),a=!0}catch(l){Wt(l,d(this,rt).parent)}return null}})),d(this,wt)===null){O(this,nn,null),a&&K(this,le,ra).call(this,R);return}d(this,Pn)===0&&(d(this,bt).before(n),O(this,nn,null),Dr(d(this,at),()=>{O(this,at,null)}),K(this,le,ra).call(this,R))}))},Bi=function(){try{if(this.is_pending=this.has_pending_snippet(),O(this,Pn,0),O(this,Wn,0),O(this,wt,Qt(()=>{d(this,Yn).call(this,d(this,bt))})),d(this,Pn)>0){var t=O(this,nn,document.createDocumentFragment());Vo(d(this,wt),t);const n=d(this,Et).pending;O(this,at,Qt(()=>n(d(this,bt))))}else K(this,le,ra).call(this,R)}catch(n){this.error(n)}},ra=function(t){this.is_pending=!1,t.transfer_effects(d(this,zr),d(this,Br))},Oa=function(t){var n=H,r=G,a=We;Zt(d(this,rt)),xt(d(this,rt)),rr(d(this,rt).ctx);try{return Tn.ensure(),t()}finally{Zt(n),xt(r),rr(a)}},Ki=function(t,n){var r;if(!this.has_pending_snippet()){this.parent&&K(r=this.parent,le,Ki).call(r,t,n);return}O(this,Pn,d(this,Pn)+t),d(this,Pn)===0&&(K(this,le,ra).call(this,n),d(this,at)&&Dr(d(this,at),()=>{O(this,at,null)}),d(this,nn)&&(d(this,bt).before(d(this,nn)),O(this,nn,null)))},qi=function(t){d(this,wt)&&(qe(d(this,wt)),O(this,wt,null)),d(this,at)&&(qe(d(this,at)),O(this,at,null)),d(this,yt)&&(qe(d(this,yt)),O(this,yt,null)),U&&(tt(d(this,Vr)),Da(),tt(Fa()));let n=d(this,Et).failed;const r=a=>{const{reset:o,invoke_onerror:l}=K(this,le,zi).call(this,a);l(),n&&O(this,yt,K(this,le,Oa).call(this,()=>{try{return Qt(()=>{var s=H;s.b=this,s.f|=lt,n(d(this,bt),()=>a,()=>o)})}catch(s){return Wt(s,d(this,rt).parent),null}}))};Kt(()=>{var a;try{a=this.transform_error(t)}catch(o){Wt(o,d(this,rt)&&d(this,rt).parent);return}a!==null&&typeof a=="object"&&typeof a.then=="function"?a.then(r,o=>Wt(o,d(this,rt)&&d(this,rt).parent)):r(a)})};function en(e,t){var n=t==null?"":typeof t=="object"?`${t}`:t;n!==(e[Mn]??(e[Mn]=e.nodeValue))&&(e[Mn]=n,e.nodeValue=`${n}`)}function Yo(e,t){return Wo(e,t)}function zl(e,t){Ha(),t.intro=t.intro??!1;const n=t.target,r=U,a=z;try{for(var o=ct(n);o&&(o.nodeType!==Cn||o.data!==Ma);)o=Yt(o);if(!o)throw Dn;qt(!0),tt(o);const l=Wo(e,{...t,anchor:o});return qt(!1),l}catch(l){if(l instanceof Error&&l.message.split(`
`).some(s=>s.startsWith("https://svelte.dev/e/")))throw l;return l!==Dn&&console.warn("Failed to hydrate: ",l),t.recover===!1&&Nt(),Ha(),ol(n),qt(!1),Yo(e,t)}finally{qt(r),tt(a)}}const ya=new Map;function Wo(e,{target:t,anchor:n,props:r={},events:a,context:o,intro:l=!0,transformError:s}){Ha();var f=void 0,u=Sl(()=>{var h=n??t.appendChild(Gt());Hl(h,{pending:()=>{}},p=>{un({});var b=We;if(o&&(b.c=o),a&&(r.$$events=a),U&&mt(p,null),f=e(p,r)||ja(),U&&(H.nodes.end=z,z===null||z.nodeType!==Cn||z.data!==Wi))throw Ar(),Dn;fn()},s);var m=new Set,g=p=>{for(var b=0;b<p.length;b++){var w=p[b];if(!m.has(w)){m.add(w);var V=Fl(w);for(const Ae of[t,document]){var j=ya.get(Ae);j===void 0&&(j=new Map,ya.set(Ae,j));var X=j.get(w);X===void 0?(Ae.addEventListener(w,ai,{passive:V}),j.set(w,1)):j.set(w,X+1)}}}};return g(Re(Bo)),ti.add(g),()=>{var V;for(var p of m)for(const j of[t,document]){var b=ya.get(j),w=b.get(p);--w==0?(j.removeEventListener(p,ai),b.delete(p),b.size===0&&ya.delete(j)):b.set(p,w)}ti.delete(g),h!==n&&((V=h.parentNode)==null||V.removeChild(h))}});return si.set(f,u),f}let si=new WeakMap;function Bl(e,t){const n=si.get(e);return n?(si.delete(e),n(t)):Promise.resolve()}class _a{constructor(t,n=!0){N(this,"anchor");D(this,Ut,new Map);D(this,mn,new Map);D(this,Ht,new Map);D(this,Jn,new Set);D(this,Kr,!0);D(this,Aa,t=>{if(d(this,Ut).has(t)){var n=d(this,Ut).get(t),r=d(this,mn).get(n);if(r)Uo(r),d(this,Jn).delete(n);else{var a=d(this,Ht).get(n);a&&(Uo(a.effect),d(this,mn).set(n,a.effect),d(this,Ht).delete(n),a.fragment.lastChild.remove(),this.anchor.before(a.fragment),r=a.effect)}for(const[o,l]of d(this,Ut)){if(d(this,Ut).delete(o),o===t)break;const s=d(this,Ht).get(l);s&&(qe(s.effect),d(this,Ht).delete(l))}for(const[o,l]of d(this,mn)){if(o===n||d(this,Jn).has(o))continue;const s=()=>{if(Array.from(d(this,Ut).values()).includes(o)){var u=document.createDocumentFragment();Vo(l,u),u.append(Gt()),d(this,Ht).set(o,{effect:l,fragment:u})}else qe(l);d(this,Jn).delete(o),d(this,mn).delete(o)};d(this,Kr)||!r?(d(this,Jn).add(o),Dr(l,s,!1)):s()}}});D(this,ki,t=>{d(this,Ut).delete(t);const n=Array.from(d(this,Ut).values());for(const[r,a]of d(this,Ht))n.includes(r)||(qe(a.effect),d(this,Ht).delete(r))});this.anchor=t,O(this,Kr,n)}ensure(t,n){var r=R;n&&!d(this,mn).has(t)&&!d(this,Ht).has(t)&&d(this,mn).set(t,Qt(()=>n(this.anchor))),d(this,Ut).set(r,t),U&&(this.anchor=z),d(this,Aa).call(this,r)}}Ut=new WeakMap,mn=new WeakMap,Ht=new WeakMap,Jn=new WeakMap,Kr=new WeakMap,Aa=new WeakMap,ki=new WeakMap;function Kl(e,t,...n){var r=new _a(e);jr(()=>{const a=t()??null;r.ensure(a,a&&(o=>a(o,...n)))},Pt)}function li(e){We===null&&oa(),ft(()=>{const t=Mr(e);if(typeof t=="function")return t})}function De(e,t,n=!1){var r;U&&(r=z,Un());var a=new _a(e),o=n?Pt:0;function l(s,f){if(U){var u=Qi(r);if(s!==parseInt(u.substring(1))){var h=Fa();tt(h),a.anchor=h,qt(!1),a.ensure(s,f),qt(!0);return}}a.ensure(s,f)}jr(()=>{var s=!1;t((f,u=0)=>{s=!0,l(u,f)}),s||l(-1,null)},o)}const ql=Symbol("NaN");function Gl(e,t,n){U&&Un();var r=new _a(e);jr(()=>{var a=t();a!==a&&(a=ql),r.ensure(a,n)})}function Jo(e,t,n=!1,r=!1,a=!1,o=!1){var l=e,s="";if(n){var f=e;U&&(l=tt(ct(f)))}Je(()=>{var u=H;if(s===(s=t()??"")){U&&Un();return}if(n&&!U){u.nodes=null,f.innerHTML=s,s!==""&&mt(ct(f),f.lastChild);return}if(u.nodes!==null&&(jo(u.nodes.start,u.nodes.end),u.nodes=null),s!==""){if(U){z.data;for(var h=Un(),m=h;h!==null&&(h.nodeType!==Cn||h.data!=="");)m=h,h=Yt(h);if(h===null)throw Ar(),Dn;mt(z,m),l=tt(h);return}var g=r?Qs:a?el:void 0,p=Va(r?"svg":a?"math":"template",g);p.innerHTML=s;var b=r||a?p:p.content;if(mt(ct(b),b.lastChild),r||a)for(;ct(b);)l.before(ct(b));else l.before(b)}})}function Yl(e,t,n){var r;U&&(r=z,Un());var a=new _a(e);jr(()=>{var o=t()??null;if(U){var l=Qi(r),s=l===Ma,f=o!==null;if(s!==f){var u=Fa();tt(u),a.anchor=u,qt(!1),a.ensure(o,o&&(h=>n(h,o))),qt(!0);return}}a.ensure(o,o&&(h=>n(h,o)))},Pt)}function Wl(e,t){var n=void 0,r;No(()=>{n!==(n=t())&&(r&&(qe(r),r=null),n&&(r=Qt(()=>{Qa(()=>n(e))})))})}function Zo(e){var t,n,r="";if(typeof e=="string"||typeof e=="number")r+=e;else if(typeof e=="object")if(Array.isArray(e)){var a=e.length;for(t=0;t<a;t++)e[t]&&(n=Zo(e[t]))&&(r&&(r+=" "),r+=n)}else for(n in e)e[n]&&(r&&(r+=" "),r+=n);return r}function Jl(){for(var e,t,n=0,r="",a=arguments.length;n<a;n++)(e=arguments[n])&&(t=Zo(e))&&(r&&(r+=" "),r+=t);return r}function Zl(e){return typeof e=="object"?Jl(e):e??""}const Xo=[...` 	
\r\f \v\uFEFF`];function Xl(e,t,n){var r=e==null?"":""+e;if(n){for(var a of Object.keys(n))if(n[a])r=r?r+" "+a:a;else if(r.length)for(var o=a.length,l=0;(l=r.indexOf(a,l))>=0;){var s=l+o;(l===0||Xo.includes(r[l-1]))&&(s===r.length||Xo.includes(r[s]))?r=(l===0?"":r.substring(0,l))+r.substring(s+1):l=s}}return r===""?null:r}function Qo(e,t=!1){var n=t?" !important;":";",r="";for(var a of Object.keys(e)){var o=e[a];o!=null&&o!==""&&(r+=" "+a+": "+o+n)}return r}function ci(e){return e[0]!=="-"||e[1]!=="-"?e.toLowerCase():e}function Ql(e,t){if(t){var n="",r,a;if(Array.isArray(t)?(r=t[0],a=t[1]):r=t,e){e=String(e).replaceAll(/\/\*.*?\*\//g,"").trim();var o=!1,l=0,s=!1,f=[];r&&f.push(...Object.keys(r).map(ci)),a&&f.push(...Object.keys(a).map(ci));var u=0,h=-1;const w=e.length;for(var m=0;m<w;m++){var g=e[m];if(s?g==="/"&&e[m-1]==="*"&&(s=!1):o?o===g&&(o=!1):g==="/"&&e[m+1]==="*"?s=!0:g==='"'||g==="'"?o=g:g==="("?l++:g===")"&&l--,!s&&o===!1&&l===0){if(g===":"&&h===-1)h=m;else if(g===";"||m===w-1){if(h!==-1){var p=ci(e.substring(u,h).trim());if(!f.includes(p)){g!==";"&&m++;var b=e.substring(u,m).trim();n+=" "+b+";"}}u=m+1,h=-1}}}}return r&&(n+=Qo(r)),a&&(n+=Qo(a,!0)),n=n.trim(),n===""?null:n}return e==null?null:String(e)}function ec(e,t,n,r,a,o){var l=e[xn];if(U||l!==n||l===void 0){var s=Xl(n,r,o);(!U||s!==e.getAttribute("class"))&&(s==null?e.removeAttribute("class"):t?e.className=s:e.setAttribute("class",s)),e[xn]=n}else if(o&&a!==o)for(var f in o){var u=!!o[f];(a==null||u!==!!a[f])&&e.classList.toggle(f,u)}return o}function ui(e,t={},n,r){for(var a in n){var o=n[a];t[a]!==o&&(n[a]==null?e.style.removeProperty(a):e.style.setProperty(a,o,r))}}function tc(e,t,n,r){var a=e[tr];if(U||a!==t){var o=Ql(t,r);(!U||o!==e.getAttribute("style"))&&(o==null?e.removeAttribute("style"):e.style.cssText=o),e[tr]=t}else r&&(Array.isArray(r)?(ui(e,n==null?void 0:n[0],r[0]),ui(e,n==null?void 0:n[1],r[1],"important")):ui(e,n,r));return r}function es(e,t){t?e.hasAttribute("selected")||e.setAttribute("selected",""):e.removeAttribute("selected")}function ts(e,t){var n=!("__defaultValue"in e);!n&&e.__defaultValue===t||(e.__defaultValue=t,ns(e,!n||"__value"in e))}function ns(e,t){var n=e.__defaultValue,r=e.multiple,a=r?n??[]:null;if(!(r&&!k(a))){var o=e.selectedIndex,l=t&&r?new Set(e.selectedOptions):null;for(var s of e.options){var f=di(s);es(s,r?a.includes(f):to(f,n))}if(t)if(l!==null)for(s of e.options){var u=l.has(s);s.selected!==u&&(s.selected=u)}else e.selectedIndex!==o&&(e.selectedIndex=o)}}function fi(e,t,n=!1){if(e.multiple){if(t==null)return;if(!k(t))return al();for(var r of e.options)r.selected=t.includes(di(r));return}for(r of e.options){var a=di(r);if(to(a,t)){r.selected=!0;return}}(!n||t!==void 0)&&(e.selectedIndex=-1)}function nc(e){var t=new MutationObserver(n=>{n.every(rc)||("__defaultValue"in e&&ns(e,!1),"__value"in e&&fi(e,e.__value))});t.observe(e,{childList:!0,subtree:!0,attributes:!0,attributeFilter:["value"]}),pa(()=>{t.disconnect()})}function di(e){return"__value"in e?e.__value:e.value}function rc(e){if(e.target.closest("selectedcontent")!==null)return!0;if(e.type==="childList"){var t=[...e.addedNodes,...e.removedNodes];return t.length>0&&t.every(n=>n.nodeName==="SELECTEDCONTENT")}return!1}const Fr=Symbol("class"),Ur=Symbol("style"),rs=Symbol("is custom element"),as=Symbol("is html"),ac=En?"link":"LINK",is=En?"input":"INPUT",ic=En?"option":"OPTION",os=En?"select":"SELECT",oc=En?"progress":"PROGRESS";function hi(e){if(U){var t=!1,n=()=>{if(!t){if(t=!0,e.hasAttribute("value")){var r=e.value;Q(e,"value",null),e.value=r}if(e.hasAttribute("checked")){var a=e.checked;Q(e,"checked",null),e.checked=a}}};e[jn]=n,Kt(n),uo()}}function sc(e,t){var n=vi(e);n.value===(n.value=t??void 0)||e.value===t&&(t!==0||e.nodeName!==oc)||(e.value=t??"")}function Q(e,t,n,r){var a=vi(e);U&&(a[t]=e.getAttribute(t),t==="src"||t==="srcset"||t==="href"&&e.nodeName===ac)||a[t]!==(a[t]=n)&&(t==="loading"&&(e[kr]=n),n==null?e.removeAttribute(t):typeof n!="string"&&ls(e).has(t)?e[t]=n:e.setAttribute(t,n))}function lc(e,t,n,r,a=!1,o=!1){U&&a&&e.nodeName===is&&("defaultValue"in n||"defaultChecked"in n||hi(e));var l=vi(e),s=l[rs],f=!l[as];let u=U&&s;u&&qt(!1);var h=t||{},m=e.nodeName===ic,g=e.nodeName===os;for(var p in t)!(p in n)&&p[0]+p[1]!=="$$"&&(n[p]=null);n.class?n.class=Zl(n.class):n[Fr]&&(n.class=null),n[Ur]&&(n.style??(n.style=null));var b=ls(e);if(e.nodeName===is&&"type"in n&&("value"in n||"__value"in n)){var w=n.type;(w!==h.type||w===void 0&&e.hasAttribute("type"))&&(h.type=w,Q(e,"type",w))}for(const ee in n){let P=n[ee];if(m&&ee==="value"&&P==null){e.value=e.__value="",h[ee]=P;continue}if(ee==="class"){var V=e.namespaceURI==="http://www.w3.org/1999/xhtml";ec(e,V,P,r,t==null?void 0:t[Fr],n[Fr]),h[ee]=P,h[Fr]=n[Fr];continue}if(ee==="style"){tc(e,P,t==null?void 0:t[Ur],n[Ur]),h[ee]=P,h[Ur]=n[Ur];continue}var j=h[ee];if(!(P===j&&!(P===void 0&&e.hasAttribute(ee)))){h[ee]=P;var X=ee[0]+ee[1];if(X!=="$$")if(X==="on"){const be={},Xe="$$"+ee;let B=ee.slice(2);var Ae=Nl(B);if(Ol(B)&&(B=B.slice(0,-7),be.capture=!0),!Ae&&j){if(P!=null)continue;e.removeEventListener(B,h[Xe],be),h[Xe]=null}if(Ae)ma(B,e,P),ba([B]);else if(P!=null){let Fe=function(Ct){h[ee].call(this,Ct)};h[Xe]=Ko(B,e,Fe,be)}}else if(ee==="style")Q(e,ee,P);else if(ee==="autofocus")fl(e,!!P);else if(!s&&(ee==="__value"||ee==="value"&&P!=null))e.value=e.__value=P;else if(ee==="selected"&&m)es(e,P);else{var J=ee;f||(J=jl(J));var Ze=J==="defaultValue"||J==="defaultChecked";if(g&&J==="defaultValue")continue;if(P==null&&!s&&!Ze)if(l[ee]=null,J==="value"||J==="checked"){let be=e;const Xe=t===void 0;if(J==="value"){let B=be.defaultValue;be.removeAttribute(J),be.defaultValue=B,be.value=be.__value=Xe?B:null}else{let B=be.defaultChecked;be.removeAttribute(J),be.defaultChecked=B,be.checked=Xe?B:!1}}else e.removeAttribute(ee);else Ze||(s||typeof P!="string")&&b.has(J)?(e[J]=P,J in l&&(l[J]=Le)):typeof P!="function"&&Q(e,J,P)}}}return u&&qt(!0),h}function xa(e,t,n=[],r=[],a=[],o,l=!1,s=!1){fo(a,n,r,f=>{var u=void 0,h={},m=e.nodeName===os,g=!1;if(No(()=>{var b=t(...f.map(i)),w=lc(e,u,b,o,l,s);if(g&&m){var V=e;"defaultValue"in b&&ts(V,b.defaultValue),"value"in b&&fi(V,b.value)}for(let X of Object.getOwnPropertySymbols(h))b[X]||qe(h[X]);for(let X of Object.getOwnPropertySymbols(b)){var j=b[X];X.description===tl&&(!u||j!==u[X])&&(h[X]&&qe(h[X]),h[X]=Qt(()=>Wl(e,()=>j))),w[X]=j}u=w}),m){var p=e;Qa(()=>{var b=u;"defaultValue"in b&&ts(p,b.defaultValue),fi(p,b.value,!0),nc(p)})}g=!0})}function vi(e){return e[er]??(e[er]={[rs]:e.nodeName.includes("-"),[as]:e.namespaceURI===Ji})}var ss=new Map;function ls(e){var t=e.getAttribute("is")||e.nodeName,n=ss.get(t);if(n)return n;ss.set(t,n=new Set);for(var r,a=e,o=Element.prototype;o!==a;){r=ue(a);for(var l in r)r[l].set&&l!=="innerHTML"&&l!=="textContent"&&l!=="innerText"&&n.add(l);a=ae(a)}return n}function cc(e,t,n=t){var r=new WeakSet;dl(e,"input",async a=>{var o=a?e.defaultValue:e.value;if(o=pi(e)?gi(o):o,n(o),R!==null&&r.add(R),await Bn(),o!==(o=t())){var l=e.selectionStart,s=e.selectionEnd,f=e.value.length;if(e.value=o??"",s!==null){var u=e.value.length;l===s&&s===f&&u>f?(e.selectionStart=u,e.selectionEnd=u):(e.selectionStart=l,e.selectionEnd=Math.min(s,u))}}}),(U&&e.defaultValue!==e.value||Mr(t)==null&&e.value)&&(n(pi(e)?gi(e.value):e.value),R!==null&&r.add(R)),ga(()=>{var a=t();if(e===document.activeElement){var o=R;if(r.has(o))return}pi(e)&&a===gi(e.value)||e.type==="date"&&!a&&!e.value||a!==e.value&&(e.value=a??"")})}function pi(e){var t=e.type;return t==="number"||t==="range"}function gi(e){return e===""?null:+e}function mi(e,t){return e===t||(e==null?void 0:e[ln])===t}function $n(e=ja(),t,n,r){var a=We.r,o=H;return Qa(()=>{var l,s;return ga(()=>{l=s,s=[],Mr(()=>{mi(n(...s),e)||(t(e,...s),l&&mi(n(...l),e)&&t(null,...l))})}),()=>{let f=o;for(;f!==a&&f.parent!==null&&f.parent.f&It;)f=f.parent;const u=()=>{s&&mi(n(...s),e)&&t(null,...s)},h=f.teardown;f.teardown=()=>{u(),h==null||h()}}}),e}const uc={get(e,t){if(!e.exclude.has(t))return e.props[t]},set(e,t){return!1},getOwnPropertyDescriptor(e,t){if(!e.exclude.has(t)&&t in e.props)return{enumerable:!0,configurable:!0,value:e.props[t]}},has(e,t){return e.exclude.has(t)?!1:t in e.props},ownKeys(e){return Reflect.ownKeys(e.props).filter(t=>!e.exclude.has(t))}};function ka(e,t,n){return new Proxy({props:e,exclude:t},uc)}function _e(e,t,n,r){var a=r,o=!0,l=()=>(o&&(o=!1,a=r),a),s;s=e[t],s===void 0&&r!==void 0&&(s=l());var f;f=()=>{var g=e[t];return g===void 0?l():(o=!0,g)};var u=!1,h=Ka(()=>(u=!1,f())),m=H;return(function(g,p){if(arguments.length>0){const b=p?i(h):g;return A(h,b),u=!0,a!==void 0&&(a=b),g}return hn&&u||(m.f&Ye)!==0?h.v:i(h)})}function fc(e){return new dc(e)}class dc{constructor(t){D(this,bn);D(this,St);var o;var n=new Map,r=(l,s)=>{var f=xo(s,!1,!1);return n.set(l,f),f};const a=new Proxy({...t.props||{},$$events:{}},{get(l,s){return i(n.get(s)??r(s,Reflect.get(l,s)))},has(l,s){return s===aa?!0:(i(n.get(s)??r(s,Reflect.get(l,s))),Reflect.has(l,s))},set(l,s,f){return A(n.get(s)??r(s,f),f),Reflect.set(l,s,f)}});O(this,St,(t.hydrate?zl:Yo)(t.component,{target:t.target,anchor:t.anchor,props:a,context:t.context,intro:t.intro??!1,recover:t.recover,transformError:t.transformError})),(!((o=t==null?void 0:t.props)!=null&&o.$$host)||t.sync===!1)&&de(),O(this,bn,a.$$events);for(const l of Object.keys(d(this,St)))l==="$set"||l==="$destroy"||l==="$on"||T(this,l,{get(){return d(this,St)[l]},set(s){d(this,St)[l]=s},enumerable:!0});d(this,St).$set=l=>{Object.assign(a,l)},d(this,St).$destroy=()=>{Bl(d(this,St))}}$set(t){d(this,St).$set(t)}$on(t,n){d(this,bn)[t]=d(this,bn)[t]||[];const r=(...a)=>n.call(this,...a);return d(this,bn)[t].push(r),()=>{d(this,bn)[t]=d(this,bn)[t].filter(a=>a!==r)}}$destroy(){d(this,St).$destroy()}}bn=new WeakMap,St=new WeakMap;let cs=class{};typeof HTMLElement=="function"&&(cs=class extends HTMLElement{constructor(t,n,r){super();N(this,"$$ctor");N(this,"$$s");N(this,"$$c");N(this,"$$cn",!1);N(this,"$$d",{});N(this,"$$r",!1);N(this,"$$p_d",{});N(this,"$$l",{});N(this,"$$l_u",new Map);N(this,"$$me");N(this,"$$shadowRoot",null);this.$$ctor=t,this.$$s=n,r&&(this.$$shadowRoot=this.attachShadow(r))}addEventListener(t,n,r){if(this.$$l[t]=this.$$l[t]||[],this.$$l[t].push(n),this.$$c){const a=this.$$c.$on(t,n);this.$$l_u.set(n,a)}super.addEventListener(t,n,r)}removeEventListener(t,n,r){if(super.removeEventListener(t,n,r),this.$$c){const a=this.$$l_u.get(n);a&&(a(),this.$$l_u.delete(n))}}async connectedCallback(){if(this.$$cn=!0,!this.$$c){let t=function(a){return o=>{const l=Va("slot");a!=="default"&&(l.name=a),W(o,l)}};if(await Promise.resolve(),!this.$$cn||this.$$c)return;const n={},r=hc(this);for(const a of this.$$s)a in r&&(a==="default"&&!this.$$d.children?(this.$$d.children=t(a),n.default=!0):n[a]=t(a));for(const a of this.attributes){const o=this.$$g_p(a.name);o in this.$$d||(this.$$d[o]=Ea(o,a.value,this.$$p_d,"toProp"))}for(const a in this.$$p_d)!(a in this.$$d)&&this[a]!==void 0&&(this.$$d[a]=this[a],delete this[a]);this.$$c=fc({component:this.$$ctor,target:this.$$shadowRoot||this,props:{...this.$$d,$$slots:n,$$host:this}}),this.$$me=El(()=>{ga(()=>{var a;this.$$r=!0;for(const o of Me(this.$$c)){if(!((a=this.$$p_d[o])!=null&&a.reflect))continue;this.$$d[o]=this.$$c[o];const l=Ea(o,this.$$d[o],this.$$p_d,"toAttribute");l==null?this.removeAttribute(this.$$p_d[o].attribute||o):this.setAttribute(this.$$p_d[o].attribute||o,l)}this.$$r=!1})});for(const a in this.$$l)for(const o of this.$$l[a]){const l=this.$$c.$on(a,o);this.$$l_u.set(o,l)}this.$$l={}}}attributeChangedCallback(t,n,r){var a;this.$$r||(t=this.$$g_p(t),this.$$d[t]=Ea(t,r,this.$$p_d,"toProp"),(a=this.$$c)==null||a.$set({[t]:this.$$d[t]}))}disconnectedCallback(){this.$$cn=!1,Promise.resolve().then(()=>{!this.$$cn&&this.$$c&&(this.$$c.$destroy(),this.$$me(),this.$$c=void 0)})}$$g_p(t){return Me(this.$$p_d).find(n=>this.$$p_d[n].attribute===t||!this.$$p_d[n].attribute&&n.toLowerCase()===t)||t}});function Ea(e,t,n,r){var o;const a=(o=n[e])==null?void 0:o.type;if(t=a==="Boolean"&&typeof t!="boolean"?t!=null:t,!r||!n[e])return t;if(r==="toAttribute")switch(a){case"Object":case"Array":return t==null?null:JSON.stringify(t);case"Boolean":return t?"":null;case"Number":return t??null;default:return t}else switch(a){case"Object":case"Array":return t&&JSON.parse(t);case"Boolean":return t;case"Number":return t!=null?+t:t;default:return t}}function hc(e){const t={};return e.childNodes.forEach(n=>{t[n.slot||"default"]=!0}),t}function Rn(e,t,n,r,a,o){let l=class extends cs{constructor(){super(e,n,a),this.$$p_d=t}static get observedAttributes(){return Me(t).map(s=>(t[s].attribute||s).toLowerCase())}};return Me(t).forEach(s=>{T(l.prototype,s,{get(){return this.$$c&&s in this.$$c?this.$$c[s]:this.$$d[s]},set(f){var m;f=Ea(s,f,t),this.$$d[s]=f;var u=this.$$c;if(u){var h=(m=pe(u,s))==null?void 0:m.get;h?u[s]=f:u.$set({[s]:f})}}})}),r.forEach(s=>{T(l.prototype,s,{get(){var f;return(f=this.$$c)==null?void 0:f[s]}})}),e.element=l,l}var vc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),pc=Ce('<div class="altcha-checkbox"><input/> <svg aria-hidden="true" width="12" height="9" viewBox="0 0 12 9"><polyline points="1 5 4 8 11 1"></polyline></svg> <div class="altcha-spinner altcha-checkbox-spinner" aria-hidden="true"></div></div>');function us(e,t){un(t,!0);let n=_e(t,"loading"),r=ka(t,vc),a;function o(){a==null||a.click()}var l={get loading(){return n()},set loading(h){n(h),de()}},s=pc(),f=He(s);xa(f,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),$n(f,h=>a=h,()=>a);var u=ye(f,2);return Da(2),Ne(s),Je(()=>Q(s,"data-loading",n())),ma("click",u,o),W(e,s),fn(l)}ba(["click"]),Rn(us,{loading:{}},[],[],{mode:"open"});var gc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),mc=Ce('<div class="altcha-checkbox-native"><input/> <div class="altcha-spinner altcha-checkbox-native-spinner"></div></div>');function fs(e,t){un(t,!0);let n=_e(t,"loading"),r=ka(t,gc);var a={get loading(){return n()},set loading(s){n(s),de()}},o=mc(),l=He(o);return xa(l,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),Da(2),Ne(o),Je(()=>Q(o,"data-loading",n())),W(e,o),fn(a)}Rn(fs,{loading:{}},[],[],{mode:"open"});var bc=Ce('<div><a target="_blank" rel="noopener" class="altcha-logo" aria-hidden="true" tabindex="-1"><svg width="22" height="22" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M2.33955 16.4279C5.88954 20.6586 12.1971 21.2105 16.4279 17.6604C18.4699 15.947 19.6548 13.5911 19.9352 11.1365L17.9886 10.4279C17.8738 12.5624 16.909 14.6459 15.1423 16.1284C11.7577 18.9684 6.71167 18.5269 3.87164 15.1423C1.03163 11.7577 1.4731 6.71166 4.8577 3.87164C8.24231 1.03162 13.2883 1.4731 16.1284 4.8577C16.9767 5.86872 17.5322 7.02798 17.804 8.2324L19.9522 9.01429C19.7622 7.07737 19.0059 5.17558 17.6604 3.57212C14.1104 -0.658624 7.80283 -1.21043 3.57212 2.33956C-0.658625 5.88958 -1.21046 12.1971 2.33955 16.4279Z" fill="currentColor"></path><path d="M3.57212 2.33956C1.65755 3.94607 0.496389 6.11731 0.12782 8.40523L2.04639 9.13961C2.26047 7.15832 3.21057 5.25375 4.8577 3.87164C8.24231 1.03162 13.2883 1.4731 16.1284 4.8577L13.8302 6.78606L19.9633 9.13364C19.7929 7.15555 19.0335 5.20847 17.6604 3.57212C14.1104 -0.658624 7.80283 -1.21043 3.57212 2.33956Z" fill="currentColor"></path><path d="M7 10H5C5 12.7614 7.23858 15 10 15C12.7614 15 15 12.7614 15 10H13C13 11.6569 11.6569 13 10 13C8.3431 13 7 11.6569 7 10Z" fill="currentColor"></path></svg></a></div>');function bi(e,t){un(t,!0);let n=_e(t,"strings");const r="https://altcha.org";var a={get strings(){return n()},set strings(s){n(s),de()}},o=bc(),l=He(o);return Q(l,"href",r),Ne(o),Je(()=>Q(l,"aria-label",n().ariaLinkLabel)),W(e,o),fn(a)}Rn(bi,{strings:{}},[],[],{mode:"open"});var wc=Ce('<div class="altcha-footer"><p></p> <!></div>');function wi(e,t){un(t,!0);let n=_e(t,"logo"),r=_e(t,"strings");var a={get logo(){return n()},set logo(u){n(u),de()},get strings(){return r()},set strings(u){r(u),de()}},o=wc(),l=He(o);Jo(l,()=>r().footer,!0),Ne(l);var s=ye(l,2);{var f=u=>{bi(u,{get strings(){return r()}})};De(s,u=>{n()&&u(f)})}return Ne(o),W(e,o),fn(a)}Rn(wi,{logo:{},strings:{}},[],[],{mode:"open"});var yc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),_c=Ce('<div class="altcha-switch"><input/>  <div class="altcha-switch-toggle"><div class="altcha-spinner altcha-switch-spinner"></div></div></div>');function ds(e,t){un(t,!0);let n=_e(t,"loading"),r=ka(t,yc),a;function o(){a==null||a.click()}var l={get loading(){return n()},set loading(h){n(h),de()}},s=_c(),f=He(s);xa(f,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),$n(f,h=>a=h,()=>a);var u=ye(f,2);return Ne(s),Je(()=>Q(s,"data-loading",n())),ma("click",u,o),W(e,s),fn(l)}ba(["click"]),Rn(ds,{loading:{}},[],[],{mode:"open"});var Ge=(e=>(e.ERROR="error",e.LOADING="loading",e.PLAYING="playing",e.PAUSED="paused",e.READY="ready",e))(Ge||{}),hs=(e=>(e.SHA_256="SHA-256",e.SHA_384="SHA-384",e.SHA_512="SHA-512",e))(hs||{}),ne=(e=>(e.CODE="code",e.ERROR="error",e.VERIFIED="verified",e.VERIFYING="verifying",e.UNVERIFIED="unverified",e.EXPIRED="expired",e))(ne||{}),xc=Ce('<div class="altcha-code-challenge-title"> </div>'),kc=Ce('<div class="altcha-spinner"></div>'),Ec=oi('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M12.8659 3.00017L22.3922 19.5002C22.6684 19.9785 22.5045 20.5901 22.0262 20.8662C21.8742 20.954 21.7017 21.0002 21.5262 21.0002H2.47363C1.92135 21.0002 1.47363 20.5525 1.47363 20.0002C1.47363 19.8246 1.51984 19.6522 1.60761 19.5002L11.1339 3.00017C11.41 2.52187 12.0216 2.358 12.4999 2.63414C12.6519 2.72191 12.7782 2.84815 12.8659 3.00017ZM10.9999 16.0002V18.0002H12.9999V16.0002H10.9999ZM10.9999 9.00017V14.0002H12.9999V9.00017H10.9999Z"></path></svg>'),Sc=oi('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M15 7C15 6.44772 15.4477 6 16 6C16.5523 6 17 6.44772 17 7V17C17 17.5523 16.5523 18 16 18C15.4477 18 15 17.5523 15 17V7ZM7 7C7 6.44772 7.44772 6 8 6C8.55228 6 9 6.44772 9 7V17C9 17.5523 8.55228 18 8 18C7.44772 18 7 17.5523 7 17V7Z"></path></svg>'),Cc=oi('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M4 12H7C8.10457 12 9 12.8954 9 14V19C9 20.1046 8.10457 21 7 21H4C2.89543 21 2 20.1046 2 19V12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12V19C22 20.1046 21.1046 21 20 21H17C15.8954 21 15 20.1046 15 19V14C15 12.8954 15.8954 12 17 12H20C20 7.58172 16.4183 4 12 4C7.58172 4 4 7.58172 4 12Z"></path></svg>'),Ac=Ce('<button type="button" class="altcha-button altcha-button-secondary"><!></button>'),Tc=Ce('<audio hidden="" autoplay=""></audio>'),$c=Ce('<div class="altcha-code-challenge"><form data-code-challenge="true"><!> <div class="altcha-code-challenge-text"> </div> <img class="altcha-code-challenge-image" alt=""/> <div class="altcha-code-challenge-row"><input type="text" class="altcha-input" autocomplete="off" name="" required=""/> <!> <button type="button" class="altcha-button altcha-button-secondary"><svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M2 12C2 17.5228 6.47715 22 12 22C17.5228 22 22 17.5228 22 12C22 6.47715 17.5228 2 12 2V4C16.4183 4 20 7.58172 20 12C20 16.4183 16.4183 20 12 20C7.58172 20 4 16.4183 4 12C4 9.25022 5.38734 6.82447 7.50024 5.38451L7.5 8H9.5V2L3.5 2V4L5.99918 3.99989C3.57075 5.82434 2 8.72873 2 12Z"></path></svg></button></div> <div class="altcha-code-challenge-buttons"><button type="submit" class="altcha-button"> </button> <button type="button" class="altcha-button altcha-button-secondary"> </button></div></form> <!></div>');function vs(e,t){un(t,!0);let n=_e(t,"audioUrl"),r=_e(t,"codeChallenge"),a=_e(t,"config"),o=_e(t,"imageUrl"),l=_e(t,"onCancel"),s=_e(t,"onReload"),f=_e(t,"onSubmit"),u=_e(t,"strings"),h=Y(void 0),m=Y(void 0),g=Y(void 0),p=Y(!1),b=Y(""),w=Y(!1);li(()=>(a().disableAutoFocus||Bn().then(()=>{var C;(C=i(g))==null||C.focus()}),()=>{i(m)&&(i(m).pause(),A(m,void 0))}));function V(){A(h,Ge.PAUSED,!0)}function j(C){A(h,Ge.ERROR,!0)}function X(){A(h,Ge.READY,!0)}function Ae(){A(h,Ge.LOADING,!0)}function J(){A(h,Ge.PLAYING,!0)}function Ze(){A(h,Ge.PAUSED,!0)}function ee(C){var re;C.code==="Space"?(C.preventDefault(),C.stopPropagation(),Xe()):C.code==="Escape"&&(C.preventDefault(),C.stopPropagation(),(re=l())==null||re())}function P(C){var re;C.preventDefault(),C.stopPropagation(),(re=f())==null||re(i(b))}function be(C){C.play().catch(re=>{if(!(re instanceof DOMException&&re.name==="AbortError"))throw re})}function Xe(){i(m)?i(h)===Ge.LOADING||(i(m).paused?(n()&&i(m).src!==n()&&(i(m).src=n()),i(m).currentTime=0,be(i(m))):i(m).pause()):(A(w,!0),requestAnimationFrame(()=>{i(m)&&n()&&(i(m).src=n(),be(i(m)))}))}var B={get audioUrl(){return n()},set audioUrl(C){n(C),de()},get codeChallenge(){return r()},set codeChallenge(C){r(C),de()},get config(){return a()},set config(C){a(C),de()},get imageUrl(){return o()},set imageUrl(C){o(C),de()},get onCancel(){return l()},set onCancel(C){l(C),de()},get onReload(){return s()},set onReload(C){s(C),de()},get onSubmit(){return f()},set onSubmit(C){f(C),de()},get strings(){return u()},set strings(C){u(C),de()}},Fe=$c(),Ct=He(Fe),ht=He(Ct);{var At=C=>{var re=xc(),Xn=ir(re,!0);Je(()=>en(Xn,u().verificationRequired)),W(C,re)};De(ht,C=>{a().codeChallengeDisplay!=="standard"&&C(At)})}var xe=ye(ht,2),wn=ir(xe,!0),$=ye(xe,2),Ve=ye($,2),he=He(Ve);hi(he),he.disabled=i(p),$n(he,C=>A(g,C),()=>i(g));var _=ye(he,2);{var qr=C=>{var re=Ac(),Xn=He(re);{var Zr=it=>{var an=kc();W(it,an)},Ei=it=>{var an=Ec();W(it,an)},Si=it=>{var an=Sc();W(it,an)},Ci=it=>{var an=Cc();W(it,an)};De(Xn,it=>{i(h)===Ge.LOADING?it(Zr):i(h)===Ge.ERROR?it(Ei,1):i(h)===Ge.PLAYING?it(Si,2):it(Ci,-1)})}Ne(re),Je(()=>{Q(re,"title",u().getAudioChallenge),re.disabled=i(h)===Ge.LOADING||i(h)===Ge.ERROR,Q(re,"aria-label",i(h)===Ge.LOADING?u().loading:u().getAudioChallenge)}),je("click",re,()=>Xe(),!0),W(C,re)};De(_,C=>{r().audio&&C(qr)})}var Gr=ye(_,2);Ne(Ve);var rn=ye(Ve,2),Yr=He(rn),Ta=ir(Yr,!0),Zn=ye(Yr,2),Wr=ir(Zn,!0);Ne(rn),Ne(Ct);var Jr=ye(Ct,2);{var vt=C=>{var re=Tc();$n(re,Xn=>A(m,Xn),()=>i(m)),je("error",re,j),je("loadstart",re,Ae),je("canplay",re,X),je("pause",re,Ze),je("playing",re,J),je("ended",re,V),W(C,re)};De(Jr,C=>{i(w)&&C(vt)})}return Ne(Fe),Je(()=>{en(wn,u().enterCodeFromImage),Q($,"src",o()),Q(he,"minlength",r().length||1),Q(he,"maxlength",r().length),Q(he,"placeholder",u().enterCode),Q(he,"aria-label",i(h)===Ge.LOADING?u().loading:i(h)===Ge.PLAYING?"":u().enterCodeAria),Q(he,"aria-live",i(h)?"assertive":"polite"),Q(he,"aria-busy",i(h)===Ge.LOADING),Q(Gr,"title",u().reload),Q(Gr,"aria-label",u().reload),Q(Yr,"aria-label",u().verify),en(Ta,u().verify),Q(Zn,"aria-label",u().cancel),en(Wr,u().cancel)}),je("submit",Ct,P,!0),ma("keydown",he,ee),cc(he,()=>i(b),C=>A(b,C)),je("click",Gr,()=>{var C;return(C=s())==null?void 0:C()},!0),je("click",Zn,()=>{var C;return(C=l())==null?void 0:C()},!0),W(e,Fe),fn(B)}ba(["keydown"]),Rn(vs,{audioUrl:{},codeChallenge:{},config:{},imageUrl:{},onCancel:{},onReload:{},onSubmit:{},strings:{}},[],[],{mode:"open"});var Rc=new Set(["$$slots","$$events","$$legacy","$$host","anchor","children","display","backdrop","onClickOutside","onClickOutsideDelay","onClose","placement","updateUISignal","variant"]),Ic=Ce('<div class="altcha-popover-backdrop" data-backdrop=""></div>'),Pc=Ce('<div class="altcha-popover-arrow"></div>'),Oc=Ce('<div role="button" class="altcha-popover-close">&times;</div>'),Lc=Ce('<!> <div><!> <!> <div class="altcha-popover-content"><!></div></div>',1);function yi(e,t){un(t,!0);let n=_e(t,"anchor"),r=_e(t,"children"),a=_e(t,"display",7,"standard"),o=_e(t,"backdrop",7,!1),l=_e(t,"onClickOutside"),s=_e(t,"onClickOutsideDelay",7,600),f=_e(t,"onClose"),u=_e(t,"placement",7,"auto"),h=_e(t,"updateUISignal"),m=_e(t,"variant",7,"neutral"),g=ka(t,Rc),p=Y(void 0),b=Y(void 0),w=Y(!1),V=Y(0);ft(()=>{u()!=="auto"&&A(w,u()==="top")}),ft(()=>{h()&&Ze()}),li(()=>{const $=a()==="bottomsheet"||a()==="overlay";return $&&(i(b)&&document.body.append(i(b)),i(p)&&document.body.append(i(p))),Ze(),Bn().then(()=>{A(V,Date.now(),!0)}),()=>{$&&(i(b)&&document.body.removeChild(i(b)),i(p)&&document.body.removeChild(i(p)))}});function j(){var $;($=f())==null||$()}function X($){var he,_;const Ve=$.target;!((he=i(p))!=null&&he.contains(Ve))&&(!s()||i(V)+s()<Date.now())&&((_=l())==null||_())}function Ae(){Ze()}function J(){Ze()}function Ze(){if(n()&&u()==="auto"&&i(p)){const $=n().getBoundingClientRect(),he=document.documentElement.clientHeight-($.top+$.height)<i(p).clientHeight;i(w)!==he&&A(w,he)}}var ee={get anchor(){return n()},set anchor($){n($),de()},get children(){return r()},set children($){r($),de()},get display(){return a()},set display($="standard"){a($),de()},get backdrop(){return o()},set backdrop($=!1){o($),de()},get onClickOutside(){return l()},set onClickOutside($){l($),de()},get onClickOutsideDelay(){return s()},set onClickOutsideDelay($=600){s($),de()},get onClose(){return f()},set onClose($){f($),de()},get placement(){return u()},set placement($="auto"){u($),de()},get updateUISignal(){return h()},set updateUISignal($){h($),de()},get variant(){return m()},set variant($="neutral"){m($),de()}},P=Lc();je("click",Hn,X,!0),je("resize",Hn,Ae),je("scroll",Hn,J);var be=ar(P);{var Xe=$=>{var Ve=Ic();$n(Ve,he=>A(b,he),()=>i(b)),W($,Ve)};De(be,$=>{o()&&$(Xe)})}var B=ye(be,2);xa(B,()=>({...g,class:`altcha-popover ${(t.class||"")??""}`,"data-popover":!0,"data-variant":m(),"data-top":i(w),"data-display":a()}));var Fe=He(B);{var Ct=$=>{var Ve=Pc();W($,Ve)};De(Fe,$=>{a()==="standard"&&$(Ct)})}var ht=ye(Fe,2);{var At=$=>{var Ve=Oc();je("click",Ve,j,!0),W($,Ve)};De(ht,$=>{a()!=="standard"&&$(At)})}var xe=ye(ht,2),wn=He(xe);return Kl(wn,()=>r()??Ie),Ne(xe),Ne(B),$n(B,$=>A(p,$),()=>i(p)),W(e,P),fn(ee)}Rn(yi,{anchor:{},children:{},display:{},backdrop:{},onClickOutside:{},onClickOutsideDelay:{},onClose:{},placement:{},updateUISignal:{},variant:{}},[],[],{mode:"open"});function Nc(e){return Array.from(new Uint8Array(e)).map(t=>t.toString(16).padStart(2,"0")).join("")}function Mc(e,t="altcha-css",n){var r,a;if(typeof document<"u"&&document&&!document.getElementById(t)){const o=document.createElement("style");o.id=t,o.textContent=e;const l=((r=document.currentScript)==null?void 0:r.nonce)??((a=document.querySelector('meta[name="csp-nonce"]'))==null?void 0:a.content);l&&(o.nonce=l),document.head.appendChild(o)}}Object.values(hs);async function ps(e){var g;const{challenge:t,concurrency:n=navigator.hardwareConcurrency,controller:r=new AbortController,createWorker:a,onOutOfMemory:o=p=>p>1?Math.floor(p/2):0,counterMode:l,timeout:s}=e,f=Math.min(16,Math.max(1,n)),u=[],h=()=>{for(const p of u)p.terminate()};for(let p=0;p<f;p++)u.push(await a(t.parameters.algorithm));let m=null;try{m=await Promise.race(u.map((p,b)=>(r.signal.addEventListener("abort",()=>{p.postMessage({type:"abort"})}),new Promise((w,V)=>{p.addEventListener("error",j=>{V(j)}),p.addEventListener("message",j=>{if(j.data){for(const X of u)X!==p&&X.postMessage({type:"abort"});if(j.data.error)return V(new Error(j.data.error))}w(j.data)}),p.postMessage({challenge:t,counterMode:l,counterStart:b,counterStep:f,timeout:s,type:"work"})}))))}catch(p){if(p instanceof Error&&!!((g=p==null?void 0:p.message)!=null&&g.includes("Out of memory"))&&o){h();const w=o(f);if(w)return ps({...e,challenge:t,controller:r,concurrency:w,createWorker:a})}throw p}finally{h()}return r.signal.aborted?null:m||null}class jc{constructor(t={}){N(this,"TAG_CODES",{INPUT:1,TEXTAREA:2,SELECT:3,BUTTON:4,A:5,DETAILS:6,SUMMARY:7,IFRAME:8,VIDEO:9,AUDIO:10});N(this,"maxSamples");N(this,"sampleInterval");N(this,"target");N(this,"focusStartTime",0);N(this,"focusInteraction",0);N(this,"focusInteractionTimer",null);N(this,"lastPointerSample",0);N(this,"lastTouchSample",0);N(this,"lastScrollSample",0);N(this,"pendingPointer",null);N(this,"pendingTouch",null);N(this,"focus",[]);N(this,"pointer",[]);N(this,"scroll",[]);N(this,"touch",[]);N(this,"onFocus",t=>{if(this.focusInteraction===2)return;const n=t.target;if(!(n instanceof Element))return;const r=performance.now();this.focusStartTime===0&&(this.focusStartTime=r),this.focus.push([Math.round(r-this.focusStartTime),n.tabIndex,this.TAG_CODES[n.tagName]??0,this.focusInteraction?1:0]),this.evict(this.focus)});N(this,"onInteraction",t=>{this.focusInteraction="keyCode"in t?1:2,this.focusInteractionTimer&&clearTimeout(this.focusInteractionTimer),this.focusInteractionTimer=setTimeout(()=>{this.focusInteraction=0},100)});N(this,"onPointer",t=>{if(t.pointerType==="touch")return;const n=t.timeStamp||performance.now();this.pendingPointer=[Math.round(t.clientX),Math.round(t.clientY),Math.round(n)],n-this.lastPointerSample>=this.sampleInterval&&(this.pointer.push(this.pendingPointer),this.lastPointerSample=n,this.pendingPointer=null,this.evict(this.pointer))});N(this,"onScroll",()=>{const t=performance.now();t-this.lastScrollSample<this.sampleInterval||(this.scroll.push([Math.round(window.scrollY),Math.round(t)]),this.lastScrollSample=t,this.evict(this.scroll))});N(this,"onTouchMove",t=>{const n=t.timeStamp||performance.now(),r=t.touches[0];r&&(this.pendingTouch=[Math.round(r.clientX),Math.round(r.clientY),Math.round(n),Math.round(r.force*1e3)/1e3,Math.round(r.radiusX||0),Math.round(r.radiusY||0)],n-this.lastTouchSample>=this.sampleInterval&&(this.touch.push(this.pendingTouch),this.lastTouchSample=n,this.pendingTouch=null,this.evict(this.touch)))});const{maxSamples:n=60,sampleInterval:r=50,target:a=window}=t;this.maxSamples=n,this.sampleInterval=r,this.target=a,this.attach()}destroy(){const t={capture:!0};this.target.removeEventListener("focusin",this.onFocus,t),this.target.removeEventListener("keydown",this.onInteraction,t),this.target.removeEventListener("pointerdown",this.onInteraction,t),this.target.removeEventListener("pointermove",this.onPointer,t),this.target.removeEventListener("scroll",this.onScroll,t),this.target.removeEventListener("touchmove",this.onTouchMove,t)}export(){return{focus:this.focus,maxTouchPoints:navigator.maxTouchPoints||0,pointer:this.pointer,scroll:this.scroll,time:Date.now(),touch:this.touch}}attach(){const t={passive:!0,capture:!0};this.target.addEventListener("focusin",this.onFocus,t),this.target.addEventListener("keydown",this.onInteraction,t),this.target.addEventListener("pointerdown",this.onInteraction,t),this.target.addEventListener("pointermove",this.onPointer,t),this.target.addEventListener("scroll",this.onScroll,t),this.target.addEventListener("touchmove",this.onTouchMove,t)}evict(t){t.length>this.maxSamples&&t.splice(0,t.length-this.maxSamples)}}var Dc=Ce('<div class="altcha-overlay-backdrop" data-backdrop=""></div>'),Fc=Ce('<div class="altcha-overlay-content"></div>'),Uc=Ce('<div role="button" class="altcha-overlay-close">&times;</div> <!>',1),Hc=Ce('<div class="altcha-floating-arrow"></div>'),Vc=Ce('<input type="hidden"/>'),zc=Ce('<div class="altcha-error">Secure context (HTTPS) required.</div>'),gs=Ce('<div class="altcha-error"> </div>'),Bc=Ce("<!> <!>",1),Kc=Ce('<!> <div class="altcha"><!> <div class="altcha-main"><div><div class="altcha-checkbox-wrap"><!> <label><!></label></div> <!></div> <!> <!> <!></div> <!></div>',1);function qc(e,t){un(t,!0);const n=()=>lo(h,"$altchaDefaults",a),r=()=>lo(b,"$altchaI18nStore",a),[a,o]=ul(),l='input[type="text"]:not([data-no-spamfilter]), textarea:not([data-no-spamfilter])',s='input[type="submit"], button[type="submit"], button:not([type="button"]):not([type="reset"])',f=["ar","fa","he","ur"],{isSecureContext:u}=globalThis,{store:h}=globalThis.$altcha.defaults,m=navigator.hardwareConcurrency||2,g=navigator.deviceMemory||0,p=g&&g<=4?Math.min(4,m):m,b=globalThis.$altcha.i18n.store,w=t.$$host,V=(c,v)=>{Bn().then(()=>{w==null||w.dispatchEvent(new CustomEvent(c,{detail:v}))})};let j=null,X=Y(dn(new URL(location.origin))),Ae=Y(!1),J=Y(null),Ze=Y(null),ee=Y(null),P=Y(dn(ne.UNVERIFIED)),be=Y(void 0),Xe=Y(void 0),B=Y(null),Fe=Y(void 0),Ct=Y(null),ht=Y(null),At=Y(null),xe=Y(null),wn=Y(dn([])),$=Y(0),Ve=Y(dn({})),he=Y(!0);const _=nt(()=>({fetch:(c,v)=>fetch(c,v),audioChallengeLanguage:"",auto:"off",barPlacement:"bottom",challenge:"",codeChallenge:null,codeChallengeDisplay:"standard",credentials:null,debug:!1,disableAutoFocus:!1,display:"standard",floatingAnchor:"",floatingOffset:8,floatingPersist:!1,floatingPlacement:"auto",hideFooter:!1,hideLogo:!1,humanInteractionSignature:!0,language:"",mockError:!1,minDuration:500,overlayContent:"",name:"altcha",popoverPlacement:"auto",retryOnOutOfMemoryError:!0,setCookie:null,serverVerificationFields:!1,serverVerificationTimeZone:!1,test:!1,timeout:9e4,type:"checkbox",validationMessage:"",verifyFunction:null,verifyUrl:"",workers:p,...n(),...i(Ve)})),qr=nt(()=>`altcha-checkbox-${t.id||Math.floor(Math.random()*1e12).toString(16)}`),Gr=nt(()=>Wc(i(_).type)),rn=nt(()=>i(_).auto),Yr=nt(()=>i(P)===ne.VERIFYING),Ta=nt(()=>!i(_).hideFooter),Zn=nt(()=>!i(_).hideLogo&&i(_).display!=="bar"),Wr=nt(()=>Jc(r(),[i(_).language,document.documentElement.lang,...navigator.languages])),Jr=nt(()=>f.includes(i(Wr).language)?"rtl":void 0),vt=nt(()=>({...i(Wr).strings})),C=nt(()=>{var c,v,x;return(v=(c=i(J))==null?void 0:c.audio)!=null&&v.match(/^(https?:)?\//)?$a(i(J).audio,i(X),{language:i(_).audioChallengeLanguage||i(Wr).language}).toString():(x=i(J))==null?void 0:x.audio}),re=nt(()=>{var c,v,x;return(v=(c=i(J))==null?void 0:c.image)!=null&&v.match(/^(https?:)?\//)?$a(i(J).image,i(X)):(x=i(J))==null?void 0:x.image});ft(()=>{Xr({auto:t.auto,challenge:t.challenge,display:t.display,language:t.language,name:t.name,type:t.type,workers:t.workers})}),ft(()=>{t.theme?w==null||w.setAttribute("theme",t.theme):w==null||w.removeAttribute("theme")}),ft(()=>{if(t.configuration)try{Xr(JSON.parse(t.configuration))}catch{ve("unable to parse the `configuration` attribute (JSON expected)")}}),ft(()=>{i(ee)!==i(_).display&&Ra(i(_).display)}),ft(()=>{i(Ae)&&i(P)===ne.VERIFYING&&A(Ae,!1)}),ft(()=>{!i(Ae)&&i(P)===ne.VERIFIED&&A(Ae,!0)}),ft(()=>{if(!i(Ae)){const c=Ai();c&&c.checked&&(c.checked=!1)}}),ft(()=>{var c;i(P)===ne.VERIFIED&&((c=Ai())==null||c.setCustomValidity(""))}),ft(()=>{if(i(rn)==="onload"){const c=setTimeout(()=>{br()},10);return()=>{c&&clearTimeout(c)}}}),ft(()=>{i(ht)&&ve("error:",i(ht))}),ft(()=>{i(xe)&&i(_).setCookie&&fu(i(xe),i(_).setCookie)}),li(()=>{var c,v;return ve("mounted","3.5.0"),w&&globalThis.$altcha.instances.add(w),A(B,Xc(),!0),(c=i(B))==null||c.addEventListener("reset",Cs),(v=i(B))==null||v.addEventListener("submit",As,{capture:!0}),document.addEventListener("focusin",Ss),Xn(),i(_).humanInteractionSignature&&(ve("human interaction signature enabled"),j=new jc),V("load"),u||ve("secure context (HTTPS) required"),()=>{var x,y;Ei(),w&&globalThis.$altcha.instances.delete(w),i(At)&&clearTimeout(i(At)),(x=i(B))==null||x.removeEventListener("reset",Cs),(y=i(B))==null||y.removeEventListener("submit",As,{capture:!0}),document.removeEventListener("focusin",Ss),j==null||j.destroy()}});function Xn(){A(wn,[...globalThis.$altcha.plugins].map(c=>new c(w)),!0),ve("activating plugins",i(wn).map(c=>c.constructor.name));for(const c of i(wn))c.activate()}async function Zr(c,...v){let x;for(const y of i(wn))x=await y[c].call(y,...v);return x}function Ei(){for(const c of i(wn))c.destroy()}function Si(c){const[v,x]=c.salt.split("?"),y={};if(x)try{Object.assign(y,Object.fromEntries(new URLSearchParams(x).entries()))}catch{}const F={codeChallenge:c.codeChallenge,parameters:{algorithm:c.algorithm,cost:1,data:y,expiresAt:y!=null&&y.expires?parseInt(y.expires,10):void 0,keyLength:c.algorithm==="SHA-512"?64:c.algorithm==="SHA-384"?48:32,nonce:Nc(new TextEncoder().encode(c.salt)),keyPrefix:c.challenge,salt:""},signature:c.signature};return Object.defineProperties(F,{_originalSalt:{enumerable:!1,value:c.salt,writable:!1},_version:{enumerable:!1,value:1,writable:!1}}),F}function Ci(c,v){return{algorithm:c.parameters.algorithm,challenge:c.parameters.keyPrefix,number:v.counter,salt:"_originalSalt"in c?c._originalSalt:c.parameters.nonce,signature:c.signature,took:v.time||0}}async function it(c){await new Promise(v=>setTimeout(v,c))}async function an(c=i(_).challenge,v){const x=await Zr("onFetchChallenge",c);let y=null;if(x!==void 0)return x;if(typeof c=="string")if(c.startsWith("{")){ve("parsing JSON challenge");try{y=JSON.parse(c)}catch{throw new Error("Unable to parse JSON challenge.")}}else{ve("fetching challenge from",(v==null?void 0:v.method)||"GET",c),A(X,new URL(c,location.origin),!0);const F=await i(_).fetch(c,{credentials:i(_).credentials||void 0,...v});await $s(F);const L=F.headers.get("x-altcha-config");L&&lu(L);const ie=await F.json();if(ie&&"his"in ie&&ie.his){if(ve("requested HIS"),!j)throw new Error("Server requested HIS data but collector is disabled.");return an($a(ie.his.url,i(X)),{body:JSON.stringify({his:j.export()}),headers:{"content-type":"application/json"},method:"POST"})}ie&&"hisResult"in ie&&ie.hisResult&&ve("HIS result",ie.hisResult),y=ie}else if(c&&typeof c=="object")try{y=JSON.parse(JSON.stringify(c))}catch{throw new Error("Unable to parse JSON challenge.")}if(Gc(y)&&(y=Si(y)),!Yc(y))throw new Error("Challenge validation failed.");return y}function Gc(c){return c!==null&&typeof c=="object"&&"challenge"in c}function Yc(c){return!!c&&typeof c=="object"&&"parameters"in c&&!!c.parameters&&typeof c.parameters=="object"&&"algorithm"in c.parameters&&"nonce"in c.parameters&&"salt"in c.parameters&&"keyPrefix"in c.parameters}function Ai(){return document.getElementById(i(qr))}function Wc(c){switch(c){case"checkbox":return us;case"switch":return ds;case"native":default:return fs}}function Jc(c,v){const x=Object.keys(c).map(F=>F.toLowerCase());let y=v.reduce((F,L)=>(L=L.toLowerCase(),F||(c[L]?L:null)||x.find(ie=>L.split("-")[0]===ie.split("-")[0])||null),null);return c[y||""]||(y="en"),{language:y,strings:c[y]}}function Zc(c){switch(c){case"bar":return i(_).barPlacement||"bottom";case"floating":return i(_).floatingPlacement||"auto";default:return}}function Xc(){var c,v;if(t.form){const x=w==null?void 0:w.getRootNode(),y=(c=x==null?void 0:x.getElementById)==null?void 0:c.call(x,t.form);return y instanceof HTMLFormElement?y:null}return((v=i(Fe))==null?void 0:v.closest("form"))??null}function Es(c){return i(B)?Array.from(i(B).elements).filter(v=>v.matches(c)):[]}function Qc(c){return Es(l).reduce((x,y)=>{const F=y.name,L=y.value;return F&&L&&(x[F]=/\n/.test(L)?L.replace(new RegExp("(?<!\\r)\\n","g"),`\r
`):L),x},{})}function eu(){try{return Intl.DateTimeFormat().resolvedOptions().timeZone}catch{}}function $a(c,v,x){const y=new URL(c,v);if(y.search||(y.search=v.search),x)for(const F in x)x[F]!==void 0&&x[F]!==null&&y.searchParams.set(F,x[F]);return y.toString()}function tu(c){!i(Ae)&&c.currentTarget.checked?(c.preventDefault(),c.currentTarget.checked=!1,i(P)!==ne.VERIFYING&&br()):c.currentTarget.checked||(c.preventDefault(),Tt())}function nu(c){i(P)===ne.VERIFYING?c.currentTarget.setCustomValidity(i(vt).waitAlert):i(_).validationMessage&&c.currentTarget.setCustomValidity(i(_).validationMessage)}function ru(){Ra(i(_).display),Tt()}function au(){Ia()}function iu(c){const v=c.target;i(_).display==="floating"&&v&&!(w!=null&&w.contains(v))&&!v.hasAttribute("data-backdrop")&&!v.closest("[data-popover]")&&i(P)!==ne.VERIFIED&&!i(_).floatingPersist&&Ti()}function Ss(c){const v=c.target;i(rn)==="onfocus"&&i(P)===ne.UNVERIFIED&&i(B)&&v instanceof Element&&(i(B).contains(v)||v.form===i(B))&&br()}function Cs(){Ra(i(_).display),Tt()}function As(c){const v=c.target;(v==null?void 0:v.getAttribute("data-code-challenge"))!=="true"&&i(rn)==="onsubmit"&&i(P)===ne.UNVERIFIED&&(c.preventDefault(),c.stopPropagation(),A(Ct,c.submitter,!0),$i(),br().then(x=>{x&&!i(J)&&Bn().then(()=>{Ts(i(Ct))})}))}function ou(c){c.persisted&&(Ra(i(_).display),Tt())}function su(){Ia()}function lu(c){var v,x;try{const y=JSON.parse(c);y&&typeof y=="object"&&Xr({serverVerificationFields:(v=y==null?void 0:y.sentinel)==null?void 0:v.fields,serverVerificationTimeZone:(x=y==null?void 0:y.sentinel)==null?void 0:x.timeZone,verifyUrl:y.verifyurl,...y})}catch(y){ve("unable to configure from x-altcha-config header",y)}}function cu(c=20){if(!i(Fe))return;const v=i(_).floatingPlacement;if(!i(Xe)&&(A(Xe,(i(_).floatingAnchor instanceof HTMLElement?i(_).floatingAnchor:i(_).floatingAnchor?document.querySelector(i(_).floatingAnchor):Es(s)[0])||i(B),!0),!i(Xe))){ve("unable to find floating anchor element");return}const x=parseInt(i(_).floatingOffset,10)||12,y=i(Xe).getBoundingClientRect(),F=i(Fe).getBoundingClientRect(),L=document.documentElement.clientHeight,ie=document.documentElement.clientWidth,Qe=!v||v==="auto"?y.bottom+F.height+x+c>L:v==="top",we=Math.max(c,Math.min(ie-c-F.width,y.left+y.width/2-F.width/2));if(i(Fe).style.setProperty("--altcha-floating-left",`${we}px`),i(Fe).style.setProperty("--altcha-floating-top",Qe?`${y.top-(F.height+x)}px`:`${y.bottom+x}px`),i(Fe).setAttribute("data-floating-position",Qe?"top":"bottom"),i(be)){const ot=i(be).getBoundingClientRect();i(be).style.left=y.left-we+y.width/2-ot.width/2+"px"}}async function uu(c,v){const x=await Zr("onRequestServerVerification",c,v);if(x!==void 0)return x;if(ve("requesting server verification from",i(_).verifyUrl),!i(_).verifyUrl)throw new Error("Parameter verifyUrl must be set for server verification.");const y=await i(_).fetch($a(i(_).verifyUrl,i(X)),{body:JSON.stringify({code:v,fields:i(_).serverVerificationFields?Qc():void 0,payload:c,timeZone:i(_).serverVerificationTimeZone?eu():void 0}),credentials:i(_).credentials||void 0,headers:{"Content-Type":"application/json"},method:"POST"});await $s(y);const F=await y.json();return F&&typeof F=="object"&&"payload"in F&&F.payload&&V("serververification",F),F}function Ts(c){var v;i(B)&&"requestSubmit"in i(B)?i(B).requestSubmit(c):(v=i(B))!=null&&v.reportValidity()&&(c?c.click():i(B).submit())}function fu(c,v={}){const{domain:x,name:y=i(_).name,maxAge:F,path:L,sameSite:ie,secure:Qe}=v;let we=`${encodeURIComponent(y)}=${encodeURIComponent(c)}`;x&&(we+=`; Domain=${x}`),F!=null&&(we+=`; Max-Age=${F}`),L&&(we+=`; Path=${L}`),ie&&(we+=`; SameSite=${ie}`),Qe&&(we+="; Secure"),document.cookie=we}function Ra(c){switch(c){case"bar":case"floating":case"overlay":Ti(),(!i(rn)||i(rn)==="off")&&(i(Ve).auto="onsubmit");break;case"standard":$i()}i(ee)!==c&&A(ee,c,!0)}function du(c){i(At)&&clearTimeout(i(At));const v=()=>{i(P)!==ne.UNVERIFIED?(A(Ae,!1),$t(ne.EXPIRED)):Tt(),V("expired")},x=c*1e3-Date.now();x>=1?A(At,setTimeout(v,x),!0):v()}async function $s(c){var x;if(c.status>=400){if((x=c.headers.get("content-type"))!=null&&x.includes("/json")){let y;try{y=await c.json()}catch{}if(y&&"error"in y)throw new Error(`Server responded with ${c.status} - ${y.error}`)}throw new Error(`Server responded with ${c.status}.`)}const v=c.headers.get("content-type");if(!v||!v.includes("/json"))throw new Error(`Server responded with invalid content-type. Expected application/json, received ${v}.`)}async function Rs(c){var x;if(!i(xe)){$t(ne.ERROR,"Cannot verify code challenge without PoW payload.");return}$t(ne.VERIFYING);let v=null;if(i(_).verifyUrl)v=await uu(i(xe),c);else if(i(_).verifyFunction)v=await i(_).verifyFunction(i(xe),c);else{$t(ne.ERROR,"Parameter verifyUrl is required for code challenge verification.");return}v!=null&&v.payload&&(A(xe,v.payload,!0),ve("server payload",i(xe))),(v==null?void 0:v.verified)===!0?(ve("verified"),$t(ne.VERIFIED),V("verified",{payload:i(xe)}),i(rn)==="onsubmit"&&Bn().then(()=>{Ts(i(Ct))})):$t(ne.ERROR,(v==null?void 0:v.reason)||"Verification failed."),i(_).disableAutoFocus||(x=Ai())==null||x.focus()}function Xr(c){Object.assign(i(Ve),{...Object.fromEntries(Object.entries(c).filter(([v,x])=>x!==void 0))})}function hu(){return{...i(_)}}function vu(){return i(P)}function Ti(){A(he,!1)}function ve(...c){(i(_).debug||c.some(v=>v instanceof Error))&&console[c[0]instanceof Error?"error":"log"]("ALTCHA",`[name=${i(_).name}]`,...c)}function Tt(c=ne.UNVERIFIED,v=null){A(Ae,!1),A(ht,v,!0),A(xe,null),i(Ze)&&i(Ze).abort(),i(At)&&(clearTimeout(i(At)),A(At,null)),$t(c)}function $t(c,v=null){A(P,c,!0),A(ht,v,!0),V("statechange",{payload:i(xe),state:i(P)})}function $i(){A(he,!0),Bn().then(()=>{Ia()})}function Ia(){switch(i(_).display){case"floating":return cu()}A($,i($)+1)}async function br(c={}){var ot,On;const{concurrency:v=Math.max(1,i(_).workers),controller:x=new AbortController,minDuration:y=i(_).minDuration}=c,F=performance.now();let L=null,ie=null,Qe=!1;const we=await Zr("onVerify",c);if(we!==void 0)return we;Tt(ne.VERIFYING),A(Ze,x,!0);try{if(!u)throw new Error("Secure context (HTTPS) required.");if(i(_).mockError)throw new Error("Mock error.");if(i(_).test)return ve("running test mode with null challenge"),await it(Math.max(0,y-(performance.now()-F))),(ot=i(Ze))!=null&&ot.signal.aborted?(Tt(),null):(A(xe,btoa(JSON.stringify({challenge:null,solution:null,test:!0})),!0),ve("verified"),$t(ne.VERIFIED),V("verified",{payload:i(xe)}),{payload:i(xe)});if(L=await an(),!L)throw new Error("Failed to fetch challenge.");ve("challenge",L),"configuration"in L&&(ve("re-configuring from challenge",L.configuration),Xr(L.configuration)),L.parameters.expiresAt&&du(L.parameters.expiresAt),Qe="_version"in L&&L._version===1;const Vt=globalThis.$altcha.algorithms.get(L.parameters.algorithm);if(!Vt)throw new Error(`Unsupported algorithm ${L.parameters.algorithm}.`);if(ie=await ps({challenge:L,concurrency:v,controller:x,createWorker:Vt,counterMode:Qe?"string":"uint32",onOutOfMemory:js=>{if(ve("out of memory error received"),V("outofmemory"),i(_).retryOnOutOfMemoryError&&js>1){const Ds=Math.floor(js/2);return ve(`retrying with ${Ds} workers...`),Ds}},timeout:i(_).timeout}),(On=i(Ze))!=null&&On.signal.aborted)return Tt(),null;if(!ie)throw new Error("Failed to find solution.");ve("solution",ie),await it(Math.max(0,y-(performance.now()-F))),A(J,L.codeChallenge||i(_).codeChallenge||null,!0),Qe?A(xe,btoa(JSON.stringify(Ci(L,ie))),!0):A(xe,btoa(JSON.stringify({challenge:{parameters:L.parameters,signature:L.signature},solution:ie})),!0),i(J)?(ve("requesting code verification"),$t(ne.CODE),V("codechallenge",{codeChallenge:i(J)})):i(_).verifyUrl?await Rs():(ve("verified"),$t(ne.VERIFIED),V("verified",{payload:i(xe)}))}catch(Vt){return ve("verification failed",Vt),$t(ne.ERROR,String(Vt)),null}finally{A(Ze,null)}return{challenge:L,payload:i(xe),solution:ie}}var pu={configure:Xr,getConfiguration:hu,getState:vu,hide:Ti,log:ve,reset:Tt,setState:$t,show:$i,updateUI:Ia,verify:br},Is=Kc();je("scroll",Ua,au),je("click",Ua,iu),je("pageshow",Hn,ou),je("resize",Hn,su);var Ps=ar(Is);{var gu=c=>{var v=Dc();W(c,v)};De(Ps,c=>{i(_).display==="overlay"&&i(he)&&c(gu)})}var on=ye(Ps,2),Os=He(on);{var mu=c=>{var v=Uc(),x=ar(v),y=ye(x,2);{var F=L=>{var ie=Fc();Jo(ie,()=>{var Qe;return(Qe=document.querySelector(i(_).overlayContent))==null?void 0:Qe.innerHTML},!0),Ne(ie),W(L,ie)};De(y,L=>{i(_).overlayContent&&L(F)})}je("click",x,ru,!0),W(c,v)};De(Os,c=>{i(_).display==="overlay"&&i(he)&&c(mu)})}var Ri=ye(Os,2),Ii=He(Ri),Pi=He(Ii),Ls=He(Pi);{let c=nt(()=>i(_).display==="standard"&&i(rn)!=="onsubmit"||i(P)===ne.VERIFYING);Yl(Ls,()=>i(Gr),(v,x)=>{x(v,{get id(){return i(qr)},get form(){return t.form},name:"",get required(){return i(c)},get loading(){return i(Yr)},get checked(){return i(Ae)},onchange:tu,oninvalid:nu})})}var Oi=ye(Ls,2),bu=He(Oi);{var wu=c=>{var v=wa();Je(()=>en(v,i(vt).verificationRequired)),W(c,v)},yu=c=>{var v=wa();Je(()=>en(v,i(vt).verifying)),W(c,v)},_u=c=>{var v=wa();Je(()=>en(v,i(vt).verified)),W(c,v)},xu=c=>{var v=wa();Je(()=>en(v,i(vt).label)),W(c,v)};De(bu,c=>{i(P)===ne.CODE&&i(J)?c(wu):i(P)===ne.VERIFYING?c(yu,1):i(P)===ne.VERIFIED?c(_u,2):c(xu,-1)})}Ne(Oi),Ne(Pi);var ku=ye(Pi,2);{var Eu=c=>{bi(c,{get strings(){return i(vt)}})};De(ku,c=>{i(Zn)&&c(Eu)})}Ne(Ii);var Ns=ye(Ii,2);{var Su=c=>{{let v=nt(()=>i(_).display==="bar"&&i(Zn));wi(c,{get logo(){return i(v)},get strings(){return i(vt)}})}};De(Ns,c=>{i(Ta)&&c(Su)})}var Ms=ye(Ns,2);{var Cu=c=>{var v=Hc();$n(v,x=>A(be,x),()=>i(be)),W(c,v)};De(Ms,c=>{i(_).display==="floating"&&c(Cu)})}var Au=ye(Ms,2);{var Tu=c=>{var v=Vc();hi(v),Je(()=>{Q(v,"form",t.form),Q(v,"name",i(_).name),sc(v,i(xe))}),W(c,v)};De(Au,c=>{i(_).setCookie||c(Tu)})}Ne(Ri);var $u=ye(Ri,2);{var Ru=c=>{yi(c,{get anchor(){return i(Fe)},onClickOutside:()=>{u&&Tt()},get placement(){return i(_).popoverPlacement},role:"alert",variant:"error",get dir(){return i(Jr)},get updateUISignal(){return i($)},children:(v,x)=>{var y=Go(),F=ar(y);{var L=we=>{var ot=zc();W(we,ot)},ie=we=>{var ot=gs(),On=ir(ot,!0);Je(()=>en(On,i(vt).expired)),W(we,ot)},Qe=we=>{var ot=gs(),On=ir(ot,!0);Je(()=>{Q(ot,"title",i(ht)),en(On,i(vt).error)}),W(we,ot)};De(F,we=>{!i(ht)&&!u?we(L):!i(ht)&&i(P)===ne.EXPIRED?we(ie,1):we(Qe,-1)})}W(v,y)},$$slots:{default:!0}})},Iu=c=>{var v=Go(),x=ar(v);Gl(x,()=>i(J),y=>{{let F=nt(()=>i(_).codeChallengeDisplay!=="standard");yi(y,{get anchor(){return i(Fe)},get backdrop(){return i(F)},get display(){return i(_).codeChallengeDisplay},onClose:()=>{Tt()},get placement(){return i(_).popoverPlacement},role:"dialog",get"aria-label"(){return i(vt).verificationRequired},get dir(){return i(Jr)},get updateUISignal(){return i($)},children:(L,ie)=>{var Qe=Bc(),we=ar(Qe);vs(we,{get audioUrl(){return i(C)},get imageUrl(){return i(re)},onCancel:()=>Tt(),onReload:()=>br(),onSubmit:Vt=>Rs(Vt),get codeChallenge(){return i(J)},get config(){return i(_)},get strings(){return i(vt)}});var ot=ye(we,2);{var On=Vt=>{wi(Vt,{get logo(){return i(Zn)},get strings(){return i(vt)}})};De(ot,Vt=>{i(Ta)&&i(_).codeChallengeDisplay!=="standard"&&Vt(On)})}W(L,Qe)},$$slots:{default:!0}})}}),W(c,v)};De($u,c=>{i(ht)||i(P)===ne.EXPIRED||!u?c(Ru):i(J)&&i(P)===ne.CODE&&c(Iu,1)})}Ne(on),$n(on,c=>A(Fe,c),()=>i(Fe)),Je(c=>{Q(on,"data-state",i(P)),Q(on,"data-display",i(_).display||void 0),Q(on,"data-placement",c),Q(on,"data-visible",i(he)||void 0),Q(on,"dir",i(Jr)),Q(Oi,"for",i(qr)),on.dir=on.dir},[()=>Zc(i(_).display)]),W(e,Is);var Pu=fn(pu);return o(),Pu}typeof window<"u"&&window.customElements&&!customElements.get("altcha-widget")&&customElements.define("altcha-widget",Rn(qc,{auto:{type:"String"},challenge:{type:"String"},configuration:{type:"String"},display:{type:"String"},form:{type:"String"},language:{type:"String"},name:{type:"String"},theme:{type:"String"},type:{type:"String"},workers:{type:"Number"}},[],["configure","getConfiguration","getState","hide","log","reset","setState","show","updateUI","verify"]));const ms=`(function() {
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
`,bs=typeof self<"u"&&self.Blob&&new Blob(["(self.URL || self.webkitURL).revokeObjectURL(self.location.href);",ms],{type:"text/javascript;charset=utf-8"});function _i(e){let t;try{if(t=bs&&(self.URL||self.webkitURL).createObjectURL(bs),!t)throw"";const n=new Worker(t,{name:e==null?void 0:e.name});return n.addEventListener("error",()=>{(self.URL||self.webkitURL).revokeObjectURL(t)}),n}catch{return new Worker("data:text/javascript;charset=utf-8,"+encodeURIComponent(ms),{name:e==null?void 0:e.name})}}const ws=`(function() {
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
`,ys=typeof self<"u"&&self.Blob&&new Blob(["(self.URL || self.webkitURL).revokeObjectURL(self.location.href);",ws],{type:"text/javascript;charset=utf-8"});function xi(e){let t;try{if(t=ys&&(self.URL||self.webkitURL).createObjectURL(ys),!t)throw"";const n=new Worker(t,{name:e==null?void 0:e.name});return n.addEventListener("error",()=>{(self.URL||self.webkitURL).revokeObjectURL(t)}),n}catch{return new Worker("data:text/javascript;charset=utf-8,"+encodeURIComponent(ws),{name:e==null?void 0:e.name})}}return Mc(`:root {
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
}`),$altcha.algorithms.set("SHA-256",()=>new xi),$altcha.algorithms.set("SHA-384",()=>new xi),$altcha.algorithms.set("SHA-512",()=>new xi),$altcha.algorithms.set("PBKDF2/SHA-256",()=>new _i),$altcha.algorithms.set("PBKDF2/SHA-384",()=>new _i),$altcha.algorithms.set("PBKDF2/SHA-512",()=>new _i),Vs}tf();const La=()=>{};function nf(E,k){return E!=E?k==k:E!==k||E!==null&&typeof E=="object"||typeof E=="function"}function rf(E,k,I){if(E==null)return k(void 0),La;const Z=of(()=>E.subscribe(k,I));return Z.unsubscribe?()=>Z.unsubscribe():Z}const wr=[];function af(E,k=La){let I=null;const Z=new Set;function Re(pe){if(nf(E,pe)&&(E=pe,I)){const ue=!wr.length;for(const ge of Z)ge[1](),wr.push(ge,E);if(ue){for(let ge=0;ge<wr.length;ge+=2)wr[ge][0](wr[ge+1]);wr.length=0}}}function Me(pe){Re(pe(E))}function T(pe,ue=La){const ge=[pe,ue];return Z.add(ge),Z.size===1&&(I=k(Re,Me)||La),pe(E),()=>{Z.delete(ge),Z.size===0&&I&&(I(),I=null)}}return{set:Re,update:Me,subscribe:T}}function Pa(E){let k;return rf(E,I=>k=I)(),k}let ji=!1;function of(E){var k=ji;try{return ji=!0,E()}finally{ji=k}}function Bs(E){const k={get:I=>Pa(k.store)[I],set:(I,Z)=>{typeof I=="string"?Object.assign(Pa(k.store),{[I]:Z}):Object.assign(Pa(k.store),I),k.store.set(Pa(k.store))},store:af(E)};return k}globalThis.$altcha=globalThis.$altcha||{algorithms:new Map,defaults:Bs({}),i18n:Bs({}),instances:new Set,plugins:new Set};const sf={ariaLinkLabel:"Altcha (官方网站)",enterCode:"输入代码",enterCodeAria:"输入您听到的代码。按空格键播放音频。",error:"验证失败。稍后再试。",expired:"验证已过期。请重试。",footer:'由 <a href="https://altcha.org/" target="_blank" rel="noopener" aria-label="Altcha (官方网站，在新标签页中打开)">ALTCHA</a> 保护',getAudioChallenge:"获取音频挑战",label:"我不是机器人",loading:"加载中...",reload:"重新加载",verify:"验证",verificationRequired:"需要验证！",verified:"已验证",verifying:"正在验证...",waitAlert:"正在验证... 请稍等。",cancel:"取消",enterCodeFromImage:"为继续操作，请输入下图中显示的验证码。"};globalThis.$altcha.i18n.set("zh-cn",sf);let ea=null;const Di=new WeakMap;function lf(){return window.turnstile?Promise.resolve(window.turnstile):ea||(ea=new Promise((E,k)=>{const I=document.createElement("script"),Z=()=>{clearTimeout(Re),I.remove(),ea=null,k(new Error("Turnstile 服务无法加载，请稍后重试"))},Re=window.setTimeout(Z,15e3);I.src="https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit",I.async=!0,I.addEventListener("error",Z,{once:!0}),I.addEventListener("load",()=>{clearTimeout(Re),window.turnstile?E(window.turnstile):Z()},{once:!0}),document.head.append(I)}),ea)}async function cf(E,k,I,Z,Re){var T;const Me=await lf();if(Z.aborted)throw new DOMException("已取消","AbortError");return(T=Di.get(E))==null||T(),new Promise((pe,ue)=>{let ge=!1,Ue;const ae=(ke,q)=>{clearTimeout(Ie),!ge&&(ge=!0,ke?pe(ke):ue(q??new Error("Turnstile 未完成，请重新验证")))},ce=()=>{Ue&&Me.remove(Ue),Di.delete(E),Z.removeEventListener("abort",ce),ae(void 0,new DOMException("已取消","AbortError"))},Ie=window.setTimeout(()=>{Ue&&Me.remove(Ue),ae(void 0,new Error("Turnstile 验证超时，请重试"))},12e4);Z.addEventListener("abort",ce,{once:!0}),Di.set(E,ce);try{Ue=Me.render(E,{sitekey:k,action:I,language:"zh-CN",callback:ke=>ae(ke),"error-callback":()=>{Re(),ae()},"expired-callback":()=>{Re(),ae(void 0,new Error("Turnstile 验证已过期，请重试"))}})}catch(ke){Z.removeEventListener("abort",ce),ae(void 0,ke instanceof Error?ke:new Error("Turnstile 无法显示，请重试"))}})}const uf=te.forwardRef(function({purpose:k},I){const Z=te.useRef(null),Re=te.useRef(async()=>{throw new Error("人机验证尚未就绪")}),Me=te.useRef(()=>{}),[T,pe]=te.useState(""),[ue,ge]=te.useState(0);return te.useImperativeHandle(I,()=>({solve:Ue=>Re.current(Ue),reset:()=>Me.current()}),[]),te.useEffect(()=>{const Ue=Z.current;if(!Ue)return;const ae=new AbortController,ce=document.createElement("altcha-widget"),Ie=document.createElement("div");ce.setAttribute("language","zh-cn"),ce.setAttribute("workers","2"),Ue.append(ce);let ke=null,q=null;const fe=async Ee=>{if(ae.signal.aborted)throw new Error("人机验证已取消");if((q==null?void 0:q.purpose)===Ee&&q.expires>Date.now())return q.result;if(ke){if(ke.purpose===Ee)return ke.promise;await ke.promise.catch(()=>{})}const Rt=(async()=>{var lt;pe("");const $e=crypto.randomUUID().replaceAll("-",""),Se=await yr(`/auth/human/challenge?purpose=${encodeURIComponent(Ee)}`,"GET",void 0,{traceId:$e});if(ae.signal.aborted)throw new Error("人机验证已取消");let ze;if(Se.provider==="turnstile"){ce.remove(),Ie.replaceChildren(),Ue.append(Ie);const et=performance.now(),Pe=await cf(Ie,Se.sitekey??"",Ee,ae.signal,()=>{q=null,pe("Turnstile 验证已失效，请重新验证")});if(await new Promise(oe=>{var Oe;const me=setTimeout(oe,Math.max(0,Number(((Oe=Se.parameters.data)==null?void 0:Oe.minimumSeconds)??2)*1e3-(performance.now()-et)));ae.signal.addEventListener("abort",()=>{clearTimeout(me),oe()},{once:!0})}),ae.signal.aborted)throw new Error("人机验证已取消");ze={altcha:btoa(JSON.stringify({challenge:{signature:Se.signature}})),turnstile:Pe,traceId:$e}}else{Ie.remove(),ce.isConnected||Ue.append(ce),ce.reset(),await ce.configure({challenge:Se,auto:"off",workers:2,language:"zh-cn",minDuration:Number(((lt=Se.parameters.data)==null?void 0:lt.minimumSeconds)??2)*1e3,humanInteractionSignature:!1});const et=await ce.verify({controller:ae});if(!(et!=null&&et.payload)||ae.signal.aborted)throw new Error("人机验证未完成，请重试");ze={altcha:et.payload,traceId:$e}}return q={purpose:Ee,result:ze,expires:Number(Se.parameters.expiresAt)*1e3},ze})();ke={purpose:Ee,promise:Rt};try{return await Rt}catch($e){throw ae.signal.aborted||pe(Ui($e,{}).message),$e}finally{(ke==null?void 0:ke.promise)===Rt&&(ke=null)}};Re.current=fe,Me.current=()=>{q=null,ge(Ee=>Ee+1)};const st=()=>{(ce.getState()==="expired"||ce.getState()==="error")&&(q=null)};return ce.addEventListener("statechange",st),fe(k).catch(()=>{}),()=>{ae.abort(),ce.removeEventListener("statechange",st),ce.remove(),Ie.remove()}},[k,ue]),S.jsxs("div",{className:"stack","data-tour":"human-verification",children:[S.jsx("div",{ref:Z,className:"human-verification","aria-label":"人机验证"}),T&&S.jsxs(Ln,{tone:"bad",children:[T,S.jsx(Nn,{type:"button",variant:"link",onClick:()=>ge(Ue=>Ue+1),children:"重新验证"})]})]})}),Fi={login:"欢迎回来",reset:"恢复账户",register:"创建账户"},ff={login:"登录 Weir，管理你的节点与订阅。",reset:"通过邮箱验证码设置新密码。原有会话会被撤销。",register:"邀请码可附带初始套餐；其余节点与订阅权限由管理员分配。"},df={invalid_email:"email",email_taken:"email",email_suffix_denied:"email",email_disposable:"email",email_mx_missing:"email",email_mx_unavailable:"email",email_verification_required:"email",weak_password:"password",invalid_password:"password",invalid_credentials:"password",invalid_verification_code:"code",invalid_email_code:"code",invalid_code:"code",invalid_second_factor:"code",invalid_access_code:"invite_code",access_code_cooldown:"invite_code",second_factor_required:"code"};function yf({done:E}){var kn,En,Sn,Cn,Er,Sr,ia,oa,sa,la;const k=te.useId(),I=te.useRef(null),[Z,Re]=Nu(),Me=Z.get("auth"),T=Me==="verify"?"register":Me==="reset"||Me==="register"?Me:"login",pe=Mu();ju({page:"登录",tab:Fi[T]});const ue=Du({queryKey:["auth-policy"],queryFn:()=>yr("/public"),retry:!1}),[ge,Ue]=te.useState(""),[ae,ce]=te.useState(""),[Ie,ke]=te.useState(""),[q,fe]=te.useState(""),[st,Ee]=te.useState(""),[Rt,$e]=te.useState(!1),[Se,ze]=te.useState(""),[lt,et]=te.useState(!1),[Pe,oe]=te.useState(null),[me,Oe]=te.useState(""),Be=te.useMemo(()=>Fu(Pe),[Pe]),Ye=te.useMemo(()=>{if(q||T==="login"||!ae||Us(ae))return"";const M=Uu(ae,ge);return M.weak?Hu(M.reason):""},[q,T,ae,ge]),zt=M=>oe(Ui(M,df)),[It,Pt]=te.useState(0),Ot=te.useRef(null),[Na,Bt]=te.useState(!1),[Qn,sn]=te.useState("");Vu(q?"验证身份":Fi[T]);const yn=!q&&(T!=="login"||Na||!!((kn=ue.data)!=null&&kn.human_login_required)),_n=M=>{M instanceof Ju&&(M.code==="human_verification_required"||M.code==="human_verification_invalid")&&Bt(!0),zt(M)},pt=te.useRef(null),ln=te.useRef(E);ln.current=E;const[xr,aa]=te.useState("");te.useEffect(()=>{var _t;if(aa(""),$e(!1),T!=="login"||q||!((_t=ue.data)!=null&&_t.passkey_enabled))return;const M=new AbortController;return pt.current=M,Zu(M.signal).then(Lt=>{Lt&&!M.signal.aborted&&(Re({},{replace:!0}),ln.current())}).catch(Lt=>{M.signal.aborted||aa(`通行密钥暂不可用：${Ui(Lt,{}).message}仍可使用密码登录。`)}),()=>{M.abort(),pt.current===M&&(pt.current=null)}},[T,q,(En=ue.data)==null?void 0:En.passkey_enabled,Re]),te.useEffect(()=>{if(!It)return;const M=window.setTimeout(()=>Pt(_t=>Math.max(0,_t-1)),1e3);return()=>clearTimeout(M)},[It]),te.useEffect(()=>{fe(""),Ee(""),ce(""),ke(""),oe(null),Bt(!1)},[T]);const kr=T==="register"&&!((Sn=ue.data)!=null&&Sn.registration_enabled)||T==="reset"&&!((Cn=ue.data)!=null&&Cn.password_reset),er=!!q||T==="reset"||T==="register"&&((Er=ue.data)==null?void 0:Er.email_verification);function xn(M){lt||(fe(""),Ee(""),oe(null),Oe(""),Re(M==="login"?{}:{auth:M},{replace:!0}))}function tr(){ce(""),Ee(""),Re({},{replace:!0}),E()}async function Mn(){var M,_t,Lt,Nt;if(!kr){(M=pt.current)==null||M.abort(),et(!0),oe(null),Oe("");try{if(q){await yr("/auth/mfa","POST",{challenge:q,code:st}),tr();return}if(T==="login"){const cn=yn?await((_t=Ot.current)==null?void 0:_t.solve("login")):void 0;if(yn&&!cn)throw new Error("请等待人机验证就绪");const Cr=await yr("/auth/login","POST",{email:ge,password:ae,website:Qn,altcha:cn==null?void 0:cn.altcha},{traceId:cn==null?void 0:cn.traceId});ce(""),Cr.mfa_required&&Cr.challenge?(fe(Cr.challenge),Ee("")):tr();return}const An=T==="reset"?"/auth/reset":"/auth/register",nr=await((Lt=Ot.current)==null?void 0:Lt.solve(T));if(!nr)throw new Error("请等待人机验证就绪");await yr(An,"POST",{email:ge,password:ae,code:st,invite_code:T==="register"?Se:void 0,website:Qn,altcha:nr.altcha,turnstile:nr.turnstile},{traceId:nr.traceId}),xn("login"),ce(""),ke(""),Ee(""),Re({},{replace:!0}),Oe(T==="reset"?"密码已重设，请使用新密码登录。":"账户创建成功，请登录查看初始套餐与授权。")}catch(An){_n(An)}finally{(Nt=Ot.current)==null||Nt.reset(),et(!1)}}}async function jn(){var M,_t,Lt;if(!(!((M=I.current)!=null&&M.reportValidity())||lt||It)){et(!0),oe(null),Oe("");try{const Nt=await((_t=Ot.current)==null?void 0:_t.solve("email"));if(!Nt)throw new Error("请等待人机验证就绪");const An=await yr("/auth/email","POST",{email:ge,purpose:T==="reset"?"reset":"register",invite_code:T==="register"?Se:void 0,altcha:Nt.altcha,turnstile:Nt.turnstile,website:Qn},{traceId:Nt.traceId});Pt(An.retry_after??60),Oe(`若此邮箱符合条件，验证码将发送到邮箱；请检查收件箱与垃圾邮件。验证码 ${An.expires_in??600} 秒有效。`)}catch(Nt){zt(Nt)}finally{(Lt=Ot.current)==null||Lt.reset(),et(!1)}}}return S.jsxs("main",{className:"auth-screen",children:[S.jsx(zu,{demo:!0,centerLon:-35}),S.jsxs("div",{className:"auth-container",children:[S.jsx("a",{href:"/",className:"auth-brand","aria-label":`${pe.name} 首页`,children:S.jsx(Bu,{})}),S.jsx("h1",{className:"auth-title",children:q?"验证你的身份":Fi[T]}),S.jsx("p",{className:"auth-subtitle",children:q?"输入身份验证器中的六位验证码，或使用一枚未使用的恢复码。":T==="login"?`登录 ${pe.name}，管理你的节点与订阅。`:ff[T]}),S.jsx(Ku,{className:"auth-card",size:"lg",children:S.jsxs(qu,{children:[ue.isPending&&S.jsx("p",{className:"auth-hint",role:"status",children:"正在读取登录方式…"}),ue.isError&&S.jsxs(Ln,{tone:"bad",children:["登录方式暂时无法读取。",S.jsx(Nn,{type:"button",variant:"link",onClick:()=>ue.refetch(),children:"重新读取"})]}),kr&&!ue.isPending?S.jsx("div",{className:"stack",children:S.jsx(Ln,{tone:"warn",role:"status",children:ue.isError?"当前账户策略未知，请重新读取后再继续。":T==="register"?"注册暂未开放，请联系管理员创建账户。":"尚未配置邮件服务，无法找回密码。"})}):S.jsxs(Gu,{busy:lt,errors:Be,onSubmit:()=>void Mn(),className:"auth-form",children:[S.jsxs("div",{className:"auth-honeypot","aria-hidden":"true",inert:!0,children:[S.jsx("label",{htmlFor:k+"website",children:"网站"}),S.jsx(Ni,{id:k+"website",name:"website",autoComplete:"off",tabIndex:-1,value:Qn,onChange:M=>sn(M.target.value)})]}),!1,!q&&S.jsx(Qr,{label:"邮箱",htmlFor:k+"email",name:"email",children:S.jsx(Ni,{ref:I,id:k+"email",type:"email",autoComplete:T==="login"?"username webauthn":"username",required:!0,value:ge,onChange:M=>Ue(M.target.value),placeholder:"you@example.com"})}),!q&&S.jsx(Qr,{label:T==="reset"?"新密码":"密码",htmlFor:k+"password",name:"password",hint:T!=="login"?"至少 6 个字符。":void 0,customError:T!=="login"&&ae?Us(ae):"",children:S.jsx(Mi,{id:k+"password",autoComplete:T==="login"?"current-password":"new-password",required:!0,value:ae,onChange:M=>ce(M.target.value)})}),Ye&&S.jsx(Ln,{tone:"warn",role:"status",children:Ye}),!q&&(T==="reset"||T==="register")&&S.jsx(Qr,{label:"确认密码",htmlFor:k+"confirm",customError:Ie&&Ie!==ae?"两次输入的密码不一致":"",children:S.jsx(Mi,{id:k+"confirm",autoComplete:"new-password",required:!0,value:Ie,onChange:M=>ke(M.target.value)})}),T==="register"&&((Sr=ue.data)==null?void 0:Sr.invite_required)&&S.jsx(Qr,{label:"邀请码",name:"invite_code",hint:"由管理员提供，一码一用；发送验证码前会先校验。",children:S.jsx(Mi,{required:!0,minLength:51,maxLength:51,autoComplete:"off",value:Se,onChange:M=>ze(M.target.value.trim())})}),er&&S.jsxs(Qr,{label:q?Rt?"恢复码":"二次验证码":"邮箱验证码",htmlFor:k+"code",name:"code",hint:q?S.jsx("button",{type:"button",className:"weir-link text-meta",onClick:()=>{$e(M=>!M),Ee("")},children:Rt?"改用 6 位验证器动态码":"无法打开验证器？改用恢复码"}):void 0,children:[q&&Rt?S.jsx(Ni,{id:k+"code",autoComplete:"one-time-code",autoFocus:!0,required:!0,placeholder:"输入 16 位一次性恢复码",value:st,onChange:M=>Ee(M.target.value.trim())}):S.jsx(Xu,{id:k+"code",length:6,mode:"numeric",groupSize:3,autoFocus:!!q,invalid:!!(Be!=null&&Be.code),focusFirstOnInvalid:!0,value:st,onValueChange:Ee}),!q&&S.jsx(Nn,{type:"button",variant:"outline",disabled:It>0,onClick:jn,children:It?S.jsxs(S.Fragment,{children:[S.jsx(Yu,{value:It})," 秒后重新发送"]}):"发送验证码"})]}),yn&&S.jsx(uf,{ref:Ot,purpose:T}),Pe&&!Pe.field&&S.jsx(Ln,{tone:"bad",children:Pe.message}),xr&&T==="login"&&S.jsx(Ln,{tone:"warn",children:xr}),T==="register"&&!!((oa=(ia=ue.data)==null?void 0:ia.registration_email_suffixes)!=null&&oa.length)&&S.jsxs(Ln,{children:["允许的邮箱后缀：",ue.data.registration_email_suffixes.join("、")]}),me&&S.jsx(Ln,{tone:"ok",role:"status",children:me}),S.jsxs(Nn,{type:"submit",disabled:ue.isPending||!!kr,busy:lt,busyText:"正在验证…",children:[q?"验证并登录":T==="login"?"登录":T==="reset"?"重设密码":"创建账户",S.jsx(Qu,{size:16})]})]},`${T}:${q?"second-factor":"credentials"}`),S.jsxs("nav",{className:"auth-links","aria-label":"账户操作",children:[q?S.jsxs(Nn,{type:"button",variant:"link",disabled:lt,onClick:()=>{fe(""),Ee(""),oe(null)},children:[S.jsx(Hs,{size:14}),"重新登录"]}):T!=="login"?S.jsxs(Nn,{type:"button",variant:"link",disabled:lt,onClick:()=>xn("login"),children:[S.jsx(Hs,{size:14}),"返回登录"]}):S.jsxs(S.Fragment,{children:[((sa=ue.data)==null?void 0:sa.password_reset)&&S.jsx(Nn,{type:"button",variant:"link",disabled:lt,onClick:()=>xn("reset"),children:"忘记密码"}),((la=ue.data)==null?void 0:la.registration_enabled)&&S.jsx(Nn,{type:"button",variant:"link",onClick:()=>xn("register"),children:"注册账户"})]}),Wu(pe.support_url)&&S.jsx("a",{href:pe.support_url,target:"_blank",rel:"noopener noreferrer",className:"text-meta text-[var(--weir-ink-3)] underline underline-offset-4 hover:text-[var(--weir-ink)]",children:"帮助与支持"})]})]})})]})]})}export{yf as LoginPage};
