var Ou=Object.defineProperty;var Fs=S=>{throw TypeError(S)};var Nu=(S,E,I)=>E in S?Ou(S,E,{enumerable:!0,configurable:!0,writable:!0,value:I}):S[E]=I;var N=(S,E,I)=>Nu(S,typeof E!="symbol"?E+"":E,I),Oi=(S,E,I)=>E.has(S)||Fs("Cannot "+I);var d=(S,E,I)=>(Oi(S,E,"read from private field"),I?I.call(S):E.get(S)),D=(S,E,I)=>E.has(S)?Fs("Cannot add the same private member more than once"):E instanceof WeakSet?E.add(S):E.set(S,I),L=(S,E,I,J)=>(Oi(S,E,"write to private field"),J?J.call(S,I):E.set(S,I),I),K=(S,E,I)=>(Oi(S,E,"access private method"),I);import{r as Z,j as k,Y as Us,B as sn,N as Nn,b as yr,du as Ui,c as ju,d7 as Mu,g as Du,e as Fu,eZ as Uu,e0 as Hs,e1 as Hu,e2 as Vu,dW as zu,fJ as Bu,fK as Ku,aV as qu,aW as Gu,a8 as Yu,I as Ni,F as Qr,bZ as ji,c3 as Wu,ds as Zu,aj as Ju}from"./index-Bm1YBYBO.js";import{c as Xu,O as Qu}from"./passkey-DC_Hqh8X.js";import{A as ef}from"./arrow-right-BKWGilmD.js";import{A as Vs}from"./arrow-left-e6LWExwq.js";var zs={},Bs;function nf(){var _s,fr,Pn,qn,dr,hr,vr,pn,pr,ht,Hr,gn,Ut,tn,gr,Gn,fe,Hi,ta,Vi,qs,Gs,_r,tf,na,xs,ks,xt,Vr,$t,Yn,rt,kt,at,Et,nn,Wn,Ln,mr,zr,Br,mn,Ca,de,Ys,Ws,zi,Zs,Bi,ra,La,Ki,qi,Ht,bn,Vt,Zn,Kr,Aa,ki,wn,Rt;if(Bs)return zs;Bs=1;const S=!1;var E=Array.isArray,I=Array.prototype.indexOf,J=Array.prototype.includes,Le=Array.from,Me=Object.keys,T=Object.defineProperty,ye=Object.getOwnPropertyDescriptor,le=Object.getOwnPropertyDescriptors,ae=Object.prototype,gt=Array.prototype,he=Object.getPrototypeOf,Qe=Object.isExtensible;const ze=()=>{};function Ge(e){for(var t=0;t<e.length;t++)e[t]()}function X(){var e,t,n=new Promise((r,a)=>{e=r,t=a});return{promise:n,resolve:e,reject:t}}const te=2,Ie=4,ue=8,mt=1<<24,_e=16,me=32,et=64,st=128,Pe=256,Te=512,Q=1024,ie=2048,$e=4096,Oe=8192,Se=16384,St=32768,lt=1<<25,bt=65536,ct=1<<17,Na=1<<18,Bt=1<<19,Qn=1<<20,ln=65536,_n=1<<21,xn=1<<22,wt=1<<23,cn=Symbol("$state"),xr=Symbol("component"),aa=Symbol("legacy props"),kr=Symbol(""),er=Symbol("attributes"),kn=Symbol("class"),tr=Symbol("style"),jn=Symbol("text"),Mn=Symbol("form reset"),En=new class extends Error{constructor(){super(...arguments);N(this,"name","StaleReactionError");N(this,"message","The reaction that called `getAbortSignal()` was re-run or destroyed")}},Sn=!!((_s=globalThis.document)!=null&&_s.contentType)&&globalThis.document.contentType.includes("xml"),Cn=3,An=8;function Er(e){return e===this.v}function Sr(e,t){return e!=e?t==t:e!==t||e!==null&&typeof e=="object"||typeof e=="function"}function ia(e){return!Sr(e,this.v)}function oa(e){throw new Error("https://svelte.dev/e/lifecycle_outside_component")}function sa(){throw new Error("https://svelte.dev/e/async_derived_orphan")}function la(e){throw new Error("https://svelte.dev/e/effect_in_teardown")}function j(){throw new Error("https://svelte.dev/e/effect_in_unowned_derived")}function Ct(e){throw new Error("https://svelte.dev/e/effect_orphan")}function Nt(){throw new Error("https://svelte.dev/e/effect_update_depth_exceeded")}function jt(){throw new Error("https://svelte.dev/e/hydration_failed")}function Tn(){throw new Error("https://svelte.dev/e/state_descriptors_fixed")}function nr(){throw new Error("https://svelte.dev/e/state_prototype_fixed")}function un(){throw new Error("https://svelte.dev/e/state_unsafe_mutation")}function Cr(){throw new Error("https://svelte.dev/e/svelte_boundary_reset_onerror")}let Js=!1;const Xs=1,Qs=2,ja="[",Gi="[!",Yi="[?",Wi="]",Dn={},Ne=Symbol("uninitialized"),Zi="http://www.w3.org/1999/xhtml",el="http://www.w3.org/2000/svg",tl="http://www.w3.org/1998/Math/MathML",nl="@attach";let Ye=null;function rr(e){Ye=e}function fn(e,t=!1,n){Ye={p:Ye,i:!1,c:null,e:null,s:e,x:null,r:H,l:null}}function dn(e){var t=Ye,n=t.e;if(n!==null){t.e=null;for(var r of n)Oo(r)}return e!==void 0&&(t.x=e),t.i=!0,Ye=t.p,Ma(e)}function Ma(e={}){return T(e,xr,{value:!0}),e}function Ji(){return!0}let Fn=[];function Xi(){var e=Fn;Fn=[],Ge(e)}function Kt(e){if(Fn.length===0&&!Ir){var t=Fn;queueMicrotask(()=>{t===Fn&&Xi()})}Fn.push(e)}function rl(){for(;Fn.length>0;)Xi()}function al(){console.warn("https://svelte.dev/e/derived_inert")}function Ar(e){console.warn("https://svelte.dev/e/hydration_mismatch")}function il(){console.warn("https://svelte.dev/e/select_multiple_invalid_value")}function ol(){console.warn("https://svelte.dev/e/svelte_boundary_reset_noop")}let U=!1;function qt(e){U=e}let z;function tt(e){if(e===null)throw Ar(),Dn;return z=e}function Un(){return tt(Yt(z))}function je(e){if(U){if(Yt(z)!==null)throw Ar(),Dn;z=e}}function Da(e=1){if(U){for(var t=e,n=z;t--;)n=Yt(n);z=n}}function Fa(e=!0){for(var t=0,n=z;;){if(n.nodeType===An){var r=n.data;if(r===Wi){if(t===0)return n;t-=1}else(r===ja||r===Gi||r[0]==="["&&!isNaN(Number(r.slice(1))))&&(t+=1)}var a=Yt(n);e&&n.remove(),n=a}}function Qi(e){if(!e||e.nodeType!==An)throw Ar(),Dn;return e.data}function hn(e){if(typeof e!="object"||e===null||cn in e||xr in e)return e;const t=he(e);if(t!==ae&&t!==gt)return e;var n=new Map,r=E(e),a=G(0),o=zn,l=s=>{if(zn===o)return s();var f=q,u=zn;At(null),Ao(o);var h=s();return At(f),Ao(u),h};return r&&n.set("length",G(e.length)),new Proxy(e,{defineProperty(s,f,u){(!("value"in u)||u.configurable===!1||u.enumerable===!1||u.writable===!1)&&Tn();var h=n.get(f);return h===void 0?l(()=>{var m=G(u.value);return n.set(f,m),m}):A(h,u.value,!0),!0},deleteProperty(s,f){var u=n.get(f);if(u===void 0){if(f in s){const h=l(()=>G(Ne));n.set(f,h),Lr(a)}}else A(u,Ne),Lr(a);return!0},get(s,f,u){var p;if(f===cn)return e;var h=n.get(f),m=f in s;if(h===void 0&&(!m||(p=ye(s,f))!=null&&p.writable)&&(h=l(()=>{var b=hn(m?s[f]:Ne),w=G(b);return w}),n.set(f,h)),h!==void 0){var g=i(h);return g===Ne?void 0:g}return Reflect.get(s,f,u)},getOwnPropertyDescriptor(s,f){var u=Reflect.getOwnPropertyDescriptor(s,f);if(u&&"value"in u){var h=n.get(f);h&&(u.value=i(h))}else if(u===void 0){var m=n.get(f),g=m==null?void 0:m.v;if(m!==void 0&&g!==Ne)return{enumerable:!0,configurable:!0,value:g,writable:!0}}return u},has(s,f){var g;if(f===cn)return!0;var u=n.get(f),h=u!==void 0&&u.v!==Ne||Reflect.has(s,f);if(u!==void 0||H!==null&&(!h||(g=ye(s,f))!=null&&g.writable)){u===void 0&&(u=l(()=>{var p=h?hn(s[f]):Ne,b=G(p);return b}),n.set(f,u));var m=i(u);if(m===Ne)return!1}return h},set(s,f,u,h){var Ae;var m=n.get(f),g=f in s;if(r&&f==="length")for(var p=u;p<m.v;p+=1){var b=n.get(p+"");b!==void 0?A(b,Ne):p in s&&(b=l(()=>G(Ne)),n.set(p+"",b))}if(m===void 0)(!g||(Ae=ye(s,f))!=null&&Ae.writable)&&(m=l(()=>G(void 0)),A(m,hn(u)),n.set(f,m));else{g=m.v!==Ne;var w=l(()=>hn(u));A(m,w)}var V=Reflect.getOwnPropertyDescriptor(s,f);if(V!=null&&V.set&&V.set.call(h,u),!g){if(r&&typeof f=="string"){var M=n.get("length"),ee=Number(f);Number.isInteger(ee)&&ee>=M.v&&A(M,ee+1)}Lr(a)}return!0},ownKeys(s){i(a);var f=Reflect.ownKeys(s).filter(m=>{var g=n.get(m);return g===void 0||g.v!==Ne});for(var[u,h]of n)h.v!==Ne&&!(u in s)&&f.push(u);return f},setPrototypeOf(){nr()}})}function eo(e){try{if(e!==null&&typeof e=="object"&&cn in e)return e[cn]}catch{}return e}function to(e,t){return Object.is(eo(e),eo(t))}var Hn,Ua,no,ro,ao;function Ha(){if(Hn===void 0){Hn=window,Ua=document,no=/Firefox/.test(navigator.userAgent);var e=Element.prototype,t=Node.prototype,n=Text.prototype;ro=ye(t,"firstChild").get,ao=ye(t,"nextSibling").get,Qe(e)&&(e[kn]=void 0,e[er]=null,e[tr]=void 0,e.__e=void 0),Qe(n)&&(n[jn]=void 0)}}function Gt(e=""){return document.createTextNode(e)}function ut(e){return ro.call(e)}function Yt(e){return ao.call(e)}function He(e,t){if(!U)return ut(e);var n=ut(z);if(n===null)n=z.appendChild(Gt());else if(t&&n.nodeType!==Cn){var r=Gt();return n==null||n.before(r),tt(r),r}return t&&ca(n),tt(n),n}function ar(e,t=!1){if(!U){var n=ut(e);return n instanceof Comment&&n.data===""?Yt(n):n}if(t){if((z==null?void 0:z.nodeType)!==Cn){var r=Gt();return z==null||z.before(r),tt(r),r}ca(z)}return z}function ir(e,t=!1){if(!U)return ut(e);var n=He(e,t);return je(e),n}function xe(e,t=1,n=!1){let r=U?z:e;for(var a;t--;)a=r,r=Yt(r);if(!U)return r;if(n){if((r==null?void 0:r.nodeType)!==Cn){var o=Gt();return r===null?a==null||a.after(o):r.before(o),tt(o),o}ca(r)}return tt(r),r}function sl(e){e.textContent=""}function Va(e,t,n){return t==null||t===Zi?document.createElement(e):document.createElementNS(t,e)}function ca(e){if(e.nodeValue.length<65536)return;let t=e.nextSibling;for(;t!==null&&t.nodeType===Cn;)t.remove(),e.nodeValue+=t.nodeValue,t=e.nextSibling}function ll(e){var t=H;if(t===null)return q.f|=wt,e;if((t.f&St)===0&&(t.f&Ie)===0)throw e;Wt(e,t)}function Wt(e,t){if(!(t!==null&&(t.f&Se)!==0)){for(;t!==null;){if((t.f&st)!==0&&(t.f&(Se|lt))===0){if((t.f&St)===0)throw e;try{t.b.error(e);return}catch(n){e=n}}t=t.parent}throw e}}const cl=-7169;function Re(e,t){e.f=e.f&cl|t}function za(e){(e.f&Te)!==0||e.deps===null?Re(e,Q):Re(e,$e)}function io(e){if(e!==null)for(const t of e)(t.f&te)===0||(t.f&ln)===0||(t.f^=ln,io(t.deps))}function oo(e,t,n){(e.f&ie)!==0?t.add(e):(e.f&$e)!==0&&n.add(e),io(e.deps),Re(e,Q)}function so(e,t,n){if(e==null)return t(void 0),ze;const r=jr(()=>e.subscribe(t,n));return r.unsubscribe?()=>r.unsubscribe():r}const or=[];function ul(e,t=ze){let n=null;const r=new Set;function a(s){if(Sr(e,s)&&(e=s,n)){const f=!or.length;for(const u of r)u[1](),or.push(u,e);if(f){for(let u=0;u<or.length;u+=2)or[u][0](or[u+1]);or.length=0}}}function o(s){a(s(e))}function l(s,f=ze){const u=[s,f];return r.add(u),r.size===1&&(n=t(a,o)||ze),s(e),()=>{r.delete(u),r.size===0&&n&&(n(),n=null)}}return{set:a,update:o,subscribe:l}}function Tr(e){let t;return so(e,n=>t=n)(),t}let Ba=Symbol("unmounted");function lo(e,t,n){const r=n[t]??(n[t]={store:null,source:xo(void 0),unsubscribe:ze});if(r.store!==e&&!(Ba in n))if(r.unsubscribe(),r.store=e??null,e==null)r.source.v=void 0,r.unsubscribe=ze;else{var a=!0;r.unsubscribe=so(e,o=>{a?r.source.v=o:A(r.source,o)}),a=!1}return e&&Ba in n?Tr(e):i(r.source)}function fl(){const e={};function t(){pa(()=>{for(var n in e)e[n].unsubscribe();T(e,Ba,{enumerable:!1,value:!0})})}return[e,t]}function dl(e,t){if(t){const n=document.body;e.autofocus=!0,Kt(()=>{document.activeElement===n&&e.focus()})}}let co=!1;function uo(){co||(co=!0,document.addEventListener("reset",e=>{Promise.resolve().then(()=>{var t;if(!e.defaultPrevented)for(const n of e.target.elements)(t=n[Mn])==null||t.call(n)})},{capture:!0}))}function sr(e){var t=q,n=H;At(null),Jt(null);try{return e()}finally{At(t),Jt(n)}}function hl(e,t,n,r=n){e.addEventListener(t,()=>sr(n));const a=e[Mn];a?e[Mn]=()=>{a(),r(!0)}:e[Mn]=()=>r(!0),uo()}function fo(e,t,n,r){const a=Ka;var o=e.filter(p=>!p.settled),l=t.map(a);if(n.length===0&&o.length===0){r(l);return}var s=H,f=vl(),u=o.length===1?o[0].promise:o.length>1?Promise.all(o.map(p=>p.promise)):null;function h(p){if((s.f&Se)===0){f();try{r([...l,...p])}catch(b){Wt(b,s)}ua()}}var m=ho();if(n.length===0){u.then(()=>h([])).finally(m);return}function g(){Promise.all(n.map(p=>pl(p))).then(h).catch(p=>Wt(p,s)).finally(m)}u?u.then(()=>{f(),g(),ua()}):g()}function vl(){var e=H,t=q,n=Ye,r=R;return function(o=!0){Jt(e),At(t),rr(n),o&&(e.f&Se)===0&&(r==null||r.activate(),r==null||r.apply())}}function ua(e=!0){Jt(null),At(null),rr(null),e&&(R==null||R.deactivate())}function ho(){var e=H,t=e.b,n=R,r=!!(t!=null&&t.is_rendered());return t==null||t.update_pending_count(1,n),n.increment(r,e),()=>{t==null||t.update_pending_count(-1,n),n.decrement(r,e)}}function Ka(e){var t=te|ie;return H!==null&&(H.f|=Bt),{ctx:Ye,deps:null,effects:null,equals:Er,f:t,fn:e,reactions:null,rv:0,v:Ne,wv:0,parent:H,ac:null}}const $r=Symbol("obsolete");function pl(e,t,n){let r=H;r===null&&sa();var a=void 0,o=Pr(Ne),l=!q,s=new Set;return Al(()=>{var p,b;var f=H,u=X();a=u.promise;try{Promise.resolve(e()).then(u.resolve,w=>{w!==En&&u.reject(w)}).finally(ua)}catch(w){u.reject(w),ua()}var h=R;if(l){if((f.f&St)!==0)var m=ho();if((p=r.b)!=null&&p.is_rendered())(b=h.async_deriveds.get(f))==null||b.reject($r);else for(const w of s.values())w.reject($r);s.add(u),h.async_deriveds.set(f,u)}const g=(w,V=void 0)=>{m==null||m(),s.delete(u),V!==$r&&(h.activate(),V?(o.f|=wt,ha(o,V)):((o.f&wt)!==0&&(o.f^=wt),ha(o,w)),h.deactivate())};u.promise.then(g,w=>g(null,w||"unknown"))}),pa(()=>{for(const f of s)f.reject($r)}),new Promise(f=>{function u(h){function m(){h===a?f(o):u(a)}h.then(m,m)}u(a)})}function nt(e){const t=Ka(e);return So(t),t}function gl(e){var t=e.effects;if(t!==null){e.effects=null;for(var n=0;n<t.length;n+=1)Ke(t[n])}}function qa(e){var t,n=H,r=e.parent;if(!vn&&r!==null&&e.v!==Ne&&(r.f&(Se|Oe))!==0)return al(),e.v;Jt(r);try{e.f&=~ln,gl(e),t=Ro(e)}finally{Jt(n)}return t}function vo(e){var t=qa(e);if(!e.equals(t)&&(e.wv=To(),(!(R!=null&&R.is_fork)||e.deps===null)&&(R!==null?(R.capture(e,t,!0),Rr==null||Rr.capture(e,t,!0)):e.v=t,e.deps===null))){Re(e,Q);return}vn||(Be!==null?(Xa()||R!=null&&R.is_fork)&&Be.set(e,t):za(e))}function ml(e){var t;if(e.effects!==null)for(const n of e.effects)(n.teardown||n.ac)&&((t=n.teardown)==null||t.call(n),n.ac!==null&&sr(()=>{n.ac.abort(En),n.ac=null}),n.fn!==null&&(n.teardown=ze),Nr(n,0),ei(n))}function po(e){if(e.effects!==null)for(const t of e.effects)t.teardown&&t.fn!==null&&ur(t)}let Ga=null,lr=null,R=null,Rr=null,Be=null,Ya=null,Ir=!1,Wa=!1,cr=null,fa=null;var go=0;let bl=1;const Sa=class Sa{constructor(){D(this,fe);N(this,"id",bl++);D(this,fr,!1);N(this,"linked",!0);D(this,Pn,null);D(this,qn,null);N(this,"async_deriveds",new Map);N(this,"current",new Map);N(this,"previous",new Map);D(this,dr,new Set);D(this,hr,new Set);D(this,vr,0);D(this,pn,new Map);D(this,pr,null);D(this,ht,[]);D(this,Hr,[]);D(this,gn,new Set);D(this,Ut,new Set);D(this,tn,new Map);D(this,gr,new Set);N(this,"is_fork",!1);D(this,Gn,!1);lr===null?Ga=lr=this:(L(lr,qn,this),L(this,Pn,lr)),lr=this}skip_effect(t){d(this,tn).has(t)||d(this,tn).set(t,{d:[],m:[]}),d(this,gr).delete(t)}unskip_effect(t,n=r=>this.schedule(r)){var r=d(this,tn).get(t);if(r){d(this,tn).delete(t);for(var a of r.d)Re(a,ie),n(a);for(a of r.m)Re(a,$e),n(a)}d(this,gr).add(t)}capture(t,n,r=!1){t.v!==Ne&&!this.previous.has(t)&&this.previous.set(t,t.v),(t.f&wt)===0&&(this.current.set(t,[n,r]),Be==null||Be.set(t,n)),this.is_fork||(t.v=n)}activate(){R=this}deactivate(){R=null,Be=null}flush(){try{Wa=!0,R=this,K(this,fe,ta).call(this)}finally{go=0,Ya=null,cr=null,fa=null,Wa=!1,R=null,Be=null,Zt.clear()}}discard(){var t;for(const n of d(this,hr))n(this);d(this,hr).clear();for(const n of this.async_deriveds.values())n.reject($r);K(this,fe,na).call(this),(t=d(this,pr))==null||t.resolve()}register_created_effect(t){d(this,Hr).push(t)}increment(t,n){if(L(this,vr,d(this,vr)+1),t){let r=d(this,pn).get(n)??0;d(this,pn).set(n,r+1)}}decrement(t,n){if(L(this,vr,d(this,vr)-1),t){let r=d(this,pn).get(n)??0;r===1?d(this,pn).delete(n):d(this,pn).set(n,r-1)}d(this,Gn)||(L(this,Gn,!0),Kt(()=>{L(this,Gn,!1),this.linked&&this.flush()}))}transfer_effects(t,n){for(const r of t)d(this,gn).add(r);for(const r of n)d(this,Ut).add(r);t.clear(),n.clear()}oncommit(t){d(this,dr).add(t)}ondiscard(t){d(this,hr).add(t)}settled(){return(d(this,pr)??L(this,pr,X())).promise}static ensure(){if(R===null){const t=R=new Sa;!Wa&&!Ir&&Kt(()=>{d(t,fr)||t.flush()})}return R}apply(){{Be=null;return}}schedule(t){var a;if(Ya=t,(a=t.b)!=null&&a.is_pending&&(t.f&(Ie|ue|mt))!==0&&(t.f&St)===0){t.b.defer_effect(t);return}for(var n=t;n.parent!==null;){n=n.parent;var r=n.f;if(cr!==null&&n===H&&(q===null||(q.f&te)===0))return;if((r&(et|me))!==0){if((r&Q)===0)return;n.f^=Q}}d(this,ht).push(n)}};fr=new WeakMap,Pn=new WeakMap,qn=new WeakMap,dr=new WeakMap,hr=new WeakMap,vr=new WeakMap,pn=new WeakMap,pr=new WeakMap,ht=new WeakMap,Hr=new WeakMap,gn=new WeakMap,Ut=new WeakMap,tn=new WeakMap,gr=new WeakMap,Gn=new WeakMap,fe=new WeakSet,Hi=function(){if(this.is_fork)return!0;for(const r of d(this,pn).keys()){for(var t=r,n=!1;t.parent!==null;){if(d(this,tn).has(t)){n=!0;break}t=t.parent}if(!n)return!0}return!1},ta=function(){var f,u,h,m;L(this,fr,!0),go++>1e3&&(K(this,fe,na).call(this),wl());for(const g of d(this,gn))d(this,Ut).delete(g),Re(g,ie),this.schedule(g);for(const g of d(this,Ut))Re(g,$e),this.schedule(g);const t=d(this,ht);L(this,ht,[]),this.apply();var n=cr=[],r=[],a=fa=[];for(const g of t)try{K(this,fe,Vi).call(this,g,n,r)}catch(p){throw yo(g),K(this,fe,Hi).call(this)||this.discard(),p}if(R=null,a.length>0){var o=Sa.ensure();for(const g of a)o.schedule(g)}if(cr=null,fa=null,K(this,fe,Hi).call(this)){K(this,fe,_r).call(this,r),K(this,fe,_r).call(this,n);for(const[g,p]of d(this,tn))wo(g,p);a.length>0&&K(f=R,fe,ta).call(f);return}const l=K(this,fe,qs).call(this);if(l){K(this,fe,_r).call(this,r),K(this,fe,_r).call(this,n),K(u=l,fe,Gs).call(u,this);return}d(this,gn).clear(),d(this,Ut).clear();for(const g of d(this,dr))g(this);d(this,dr).clear(),Rr=this,mo(r),mo(n),Rr=null,(h=d(this,pr))==null||h.resolve();var s=R;if(d(this,vr)===0&&(d(this,ht).length===0||s!==null)&&K(this,fe,na).call(this),d(this,ht).length>0)if(s!==null){const g=s;d(g,ht).push(...d(this,ht).filter(p=>!d(g,ht).includes(p)))}else s=this;s!==null&&(Zt.clear(),K(m=s,fe,ta).call(m))},Vi=function(t,n,r){t.f^=Q;for(var a=t.first;a!==null;){var o=a.f,l=(o&(me|et))!==0,s=l&&(o&Q)!==0,f=s||(o&Oe)!==0||d(this,tn).has(a);if(!f&&a.fn!==null){l?a.f^=Q:(o&Ie)!==0?n.push(a):Or(a)&&((o&_e)!==0&&d(this,Ut).add(a),ur(a));var u=a.first;if(u!==null){a=u;continue}}for(;a!==null;){var h=a.next;if(h!==null){a=h;break}a=a.parent}}},qs=function(){for(var t=d(this,Pn);t!==null;){if(!t.is_fork){for(const[n,[,r]]of this.current)if(t.current.has(n)&&!r)return t}t=d(t,Pn)}return null},Gs=function(t){var r;for(const[a,o]of t.current)!this.previous.has(a)&&t.previous.has(a)&&this.previous.set(a,t.previous.get(a)),this.current.set(a,o);for(const[a,o]of t.async_deriveds){const l=this.async_deriveds.get(a);l&&o.promise.then(l.resolve).catch(l.reject)}t.async_deriveds.clear(),this.transfer_effects(d(t,gn),d(t,Ut));const n=a=>{var o=a.reactions;if(o!==null&&!((a.f&te)!==0&&(a.f&(ie|$e))===0))for(const f of o){var l=f.f;if((l&te)!==0)n(f);else{var s=f;l&(xn|_e)&&!this.async_deriveds.has(s)&&(d(this,Ut).delete(s),Re(s,ie),this.schedule(s))}}};for(const a of this.current.keys())n(a);this.oncommit(()=>t.discard()),K(r=t,fe,na).call(r),R=this,K(this,fe,ta).call(this)},_r=function(t){for(var n=0;n<t.length;n+=1)oo(t[n],d(this,gn),d(this,Ut))},tf=function(){var m;for(let g=Ga;g!==null;g=d(g,qn)){var t=g.id<this.id,n=[];for(const[p,[b,w]]of this.current){if(g.current.has(p)){var r=g.current.get(p)[0];if(t&&b!==r)g.current.set(p,[b,w]);else continue}n.push(p)}if(t)for(const[p,b]of this.async_deriveds){const w=g.async_deriveds.get(p);w&&b.promise.then(w.resolve).catch(w.reject)}var a=[...g.current.keys()].filter(p=>!g.current.get(p)[1]);if(!(!d(g,fr)||a.length===0)){var o=a.filter(p=>!this.current.has(p));if(o.length===0)t&&g.discard();else if(n.length>0){if(t)for(const p of d(this,gr))g.unskip_effect(p,b=>{var w;(b.f&(_e|xn))!==0?g.schedule(b):K(w=g,fe,_r).call(w,[b])});g.activate();var l=new Set,s=new Map;for(var f of n)bo(f,o,l,s);s=new Map;var u=[...g.current].filter(([p,b])=>{const w=this.current.get(p);return w?w[0]!==b[0]||w[1]!==b[1]:!0}).map(([p])=>p);if(u.length>0)for(const p of d(this,Hr))(p.f&(Se|Oe|ct))===0&&Za(p,u,s)&&((p.f&(xn|_e))!==0?(Re(p,ie),g.schedule(p)):d(g,gn).add(p));if(d(g,ht).length>0&&!d(g,Gn)){g.apply();for(var h of d(g,ht))K(m=g,fe,Vi).call(m,h,[],[]);L(g,ht,[])}g.deactivate()}}}},na=function(){if(this.linked){var t=d(this,Pn),n=d(this,qn);t===null?Ga=n:L(t,qn,n),n===null?lr=t:L(n,Pn,t),this.linked=!1}};let $n=Sa;function ve(e){var t=Ir;Ir=!0;try{for(var n;;){if(rl(),R===null)return n;R.flush()}}finally{Ir=t}}function wl(){try{Nt()}catch(e){Wt(e,Ya)}}let Mt=null;function mo(e){var t=e.length;if(t!==0){for(var n=0;n<t;){var r=e[n++];if((r.f&(Se|Oe))===0&&Or(r)&&(Mt=new Set,ur(r),r.deps===null&&r.first===null&&r.nodes===null&&r.teardown===null&&r.ac===null&&Do(r),(Mt==null?void 0:Mt.size)>0)){Zt.clear();for(const a of Mt){if((a.f&(Se|Oe))!==0)continue;const o=[a];let l=a.parent;for(;l!==null;)Mt.has(l)&&(Mt.delete(l),o.push(l)),l=l.parent;for(let s=o.length-1;s>=0;s--){const f=o[s];(f.f&(Se|Oe))===0&&ur(f)}}Mt.clear()}}Mt=null}}function bo(e,t,n,r){if(!n.has(e)&&(n.add(e),e.reactions!==null))for(const a of e.reactions){const o=a.f;(o&te)!==0?bo(a,t,n,r):(o&(xn|_e))!==0&&(o&ie)===0&&Za(a,t,r)&&(Re(a,ie),Ja(a))}}function Za(e,t,n){const r=n.get(e);if(r!==void 0)return r;if(e.deps!==null)for(const a of e.deps){if(J.call(t,a))return!0;if((a.f&te)!==0&&Za(a,t,n))return n.set(a,!0),!0}return n.set(e,!1),!1}function Ja(e){R.schedule(e)}function wo(e,t){if(!((e.f&me)!==0&&(e.f&Q)!==0)){(e.f&ie)!==0?t.d.push(e):(e.f&$e)!==0&&t.m.push(e),Re(e,Q);for(var n=e.first;n!==null;)wo(n,t),n=n.next}}function yo(e){Re(e,Q);for(var t=e.first;t!==null;)yo(t),t=t.next}let da=new Set;const Zt=new Map;let _o=!1;function Pr(e,t){var n={f:0,v:e,reactions:null,equals:Er,rv:0,wv:0};return n}function G(e,t){const n=Pr(e);return So(n),n}function xo(e,t=!1,n=!0){const r=Pr(e);return t||(r.equals=ia),r}function A(e,t,n=!1){q!==null&&(!Dt||(q.f&ct)!==0)&&Ji()&&(q.f&(te|_e|xn|ct))!==0&&(Xt===null||!Xt.has(e))&&un();let r=n?hn(t):t;return ha(e,r,fa)}function ha(e,t,n=null){if(!e.equals(t)){vn?Zt.set(e,t):Zt.has(e)||Zt.set(e,e.v);var r=$n.ensure();if(r.capture(e,t),(e.f&te)!==0){const a=e;(e.f&ie)!==0&&qa(a),Be===null&&za(a)}e.wv=To(),ko(e,ie,n),H!==null&&(H.f&Q)!==0&&(H.f&(me|et))===0&&(Tt===null?_l([e]):Tt.push(e)),!r.is_fork&&da.size>0&&!_o&&yl()}return t}function yl(){_o=!1;for(const e of da){(e.f&Q)!==0&&Re(e,$e);let t;try{t=Or(e)}catch{t=!0}t&&ur(e)}da.clear()}function Lr(e){A(e,e.v+1)}function ko(e,t,n){var r=e.reactions;if(r!==null)for(var a=r.length,o=0;o<a;o++){var l=r[o],s=l.f,f=(s&ie)===0;if(f&&Re(l,t),(s&ct)!==0)da.add(l);else if((s&te)!==0){var u=l;Be==null||Be.delete(u),(s&ln)===0&&(s&Te&&(H===null||(H.f&_n)===0)&&(l.f|=ln),ko(u,$e,n))}else if(f){var h=l;(s&_e)!==0&&Mt!==null&&Mt.add(h),n!==null?n.push(h):Ja(h)}}}let va=!1,vn=!1;function Eo(e){vn=e}let q=null,Dt=!1;function At(e){q=e}let H=null;function Jt(e){H=e}let Xt=null;function So(e){q!==null&&(Xt??(Xt=new Set)).add(e)}let ft=null,yt=0,Tt=null;function _l(e){Tt=e}let Co=1,Vn=0,zn=Vn;function Ao(e){zn=e}function To(){return++Co}function Or(e){var t=e.f;if((t&ie)!==0)return!0;if(t&te&&(e.f&=~ln),(t&$e)!==0){for(var n=e.deps,r=n.length,a=0;a<r;a++){var o=n[a];if(Or(o)&&vo(o),o.wv>e.wv)return!0}(t&Te)!==0&&Be===null&&Re(e,Q)}return!1}function $o(e,t,n=!0){var r=e.reactions;if(r!==null&&!(Xt!==null&&Xt.has(e)))for(var a=0;a<r.length;a++){var o=r[a];(o.f&te)!==0?$o(o,t,!1):t===o&&(n?Re(o,ie):(o.f&Q)!==0&&Re(o,$e),Ja(o))}}function Ro(e){var t=ft,n=yt,r=Tt,a=q,o=Xt,l=Ye,s=Dt,f=zn,u=e.f;ft=null,yt=0,Tt=null,q=(u&(me|et))===0?e:null,Xt=null,rr(e.ctx),Dt=!1,zn=++Vn,e.ac!==null&&(sr(()=>{e.ac.abort(En)}),e.ac=null);try{e.f|=_n;var h=e.fn,m=h();e.f|=St;var g=Io(e);if(Ji()&&Tt!==null&&!Dt&&g!==null&&(e.f&(te|$e|ie))===0)for(var p=0;p<Tt.length;p++)$o(Tt[p],e);if(a!==null&&a!==e){if(Vn++,a.deps!==null)for(let b=0;b<n;b+=1)a.deps[b].rv=Vn;if(t!==null)for(const b of t)b.rv=Vn;Tt!==null&&(r===null?r=Tt:r.push(...Tt))}return(e.f&wt)!==0&&(e.f^=wt),m}catch(b){return Io(e),ll(b)}finally{e.f^=_n,ft=t,yt=n,Tt=r,q=a,Xt=o,rr(l),Dt=s,zn=f}}function Io(e){var a;var t=e.deps,n=R==null?void 0:R.is_fork;if(ft!==null){var r;if(n||Nr(e,yt),t!==null&&yt>0)for(t.length=yt+ft.length,r=0;r<ft.length;r++)t[yt+r]=ft[r];else e.deps=t=ft;if(Xa()&&(e.f&Te)!==0)for(r=yt;r<t.length;r++)((a=t[r]).reactions??(a.reactions=[])).push(e)}else!n&&t!==null&&yt<t.length&&(Nr(e,yt),t.length=yt);return t}function xl(e,t){let n=t.reactions;if(n!==null){var r=I.call(n,e);if(r!==-1){var a=n.length-1;a===0?n=t.reactions=null:(n[r]=n[a],n.pop())}}if(n===null&&(t.f&te)!==0&&(ft===null||!J.call(ft,t))){var o=t;(o.f&Te)!==0&&(o.f^=Te,o.f&=~ln),o.v!==Ne&&za(o),o.ac!==null&&sr(()=>{o.ac.abort(En),o.ac=null,Re(o,ie)}),ml(o),Nr(o,0)}}function Nr(e,t){var n=e.deps;if(n!==null)for(var r=t;r<n.length;r++)xl(e,n[r])}function ur(e){var t=e.f;if((t&Se)===0){Re(e,Q);var n=H,r=va;H=e,va=(t&(me|et))===0;try{(t&(_e|mt))!==0?Tl(e):ei(e),jo(e);var a=Ro(e);e.teardown=typeof a=="function"?a:null,e.wv=Co;var o;S&&Js&&(e.f&ie)!==0&&e.deps}finally{va=r,H=n}}}async function Bn(){await Promise.resolve(),ve()}function i(e){var t=e.f,n=(t&te)!==0;if(q!==null&&!Dt){var r=H!==null&&(H.f&Se)!==0;if(!r&&(Xt===null||!Xt.has(e))){var a=q.deps;if((q.f&_n)!==0)e.rv<Vn&&(e.rv=Vn,ft===null&&a!==null&&a[yt]===e?yt++:ft===null?ft=[e]:ft.push(e));else{q.deps??(q.deps=[]),J.call(q.deps,e)||q.deps.push(e);var o=e.reactions;o===null?e.reactions=[q]:J.call(o,q)||o.push(q)}}}if(vn&&Zt.has(e))return Zt.get(e);if(n){var l=e;if(vn){var s=l.v;return((l.f&Q)===0&&l.reactions!==null||Lo(l))&&(s=qa(l)),Zt.set(l,s),s}var f=(l.f&Te)===0&&!Dt&&q!==null&&(va||(q.f&Te)!==0),u=(l.f&St)===0;Or(l)&&(f&&(l.f|=Te),vo(l)),f&&!u&&(po(l),Po(l))}if(Be!=null&&Be.has(e))return Be.get(e);if((e.f&wt)!==0)throw e.v;return e.v}function Po(e){if(e.f|=Te,e.deps!==null)for(const t of e.deps)(t.reactions??(t.reactions=[])).push(e),(t.f&te)!==0&&(t.f&Te)===0&&(po(t),Po(t))}function Lo(e){if(e.v===Ne)return!0;if(e.deps===null)return!1;for(const t of e.deps)if(Zt.has(t)||(t.f&te)!==0&&Lo(t))return!0;return!1}function jr(e){var t=Dt;try{return Dt=!0,e()}finally{Dt=t}}function kl(e){H===null&&(q===null&&Ct(),j()),vn&&la()}function El(e,t){var n=t.last;n===null?t.last=t.first=e:(n.next=e,e.prev=n,t.last=e)}function Ft(e,t){var n=H;n!==null&&(n.f&Oe)!==0&&(e|=Oe);var r={ctx:Ye,deps:null,nodes:null,f:e|ie|Te,first:null,fn:t,last:null,next:null,parent:n,b:n&&n.b,prev:null,teardown:null,wv:0,ac:null};R==null||R.register_created_effect(r);var a=r;if((e&Ie)!==0)cr!==null?cr.push(r):$n.ensure().schedule(r);else if(t!==null){try{ur(r)}catch(l){throw Ke(r),l}a.deps===null&&a.teardown===null&&a.nodes===null&&a.first===a.last&&(a.f&Bt)===0&&(a=a.first,(e&_e)!==0&&(e&bt)!==0&&a!==null&&(a.f|=bt))}if(a!==null&&(a.parent=n,n!==null&&El(a,n),q!==null&&(q.f&te)!==0&&(e&et)===0)){var o=q;(o.effects??(o.effects=[])).push(a)}return r}function Xa(){return q!==null&&!Dt}function pa(e){const t=Ft(ue,null);return Re(t,Q),t.teardown=e,t}function dt(e){kl();var t=H.f,n=!q&&(t&me)!==0&&Ye!==null&&!Ye.i;if(n){var r=Ye;(r.e??(r.e=[])).push(e)}else return Oo(e)}function Oo(e){return Ft(Ie|Qn,e)}function Sl(e){$n.ensure();const t=Ft(et|Bt,e);return()=>{Ke(t)}}function Cl(e){$n.ensure();const t=Ft(et|Bt,e);return(n={})=>new Promise(r=>{n.outro?Dr(t,()=>{Ke(t),r(void 0)}):(Ke(t),r(void 0))})}function Qa(e){return Ft(Ie,e)}function Al(e){return Ft(xn|Bt,e)}function ga(e,t=0){return Ft(ue|t,e)}function We(e,t=[],n=[],r=[]){fo(r,t,n,a=>{Ft(ue,()=>{e(...a.map(i))})})}function Mr(e,t=0){var n=Ft(_e|t,e);return n}function No(e,t=0){var n=Ft(mt|t,e);return n}function Qt(e){return Ft(me|Bt,e)}function jo(e){var t=e.teardown;if(t!==null){const n=vn,r=q;Eo(!0),At(null);try{t.call(null)}catch(a){Wt(a,e.parent)}finally{Eo(n),At(r)}}}function ei(e,t=!1){var n=e.first;for(e.first=e.last=null;n!==null;){const a=n.ac;a!==null&&sr(()=>{a.abort(En)});var r=n.next;(n.f&et)!==0?n.parent=null:Ke(n,t),n=r}}function Tl(e){for(var t=e.first;t!==null;){var n=t.next;(t.f&me)===0&&Ke(t),t=n}}function Ke(e,t=!0){var n=!1;(t||(e.f&Na)!==0)&&e.nodes!==null&&e.nodes.end!==null&&(Mo(e.nodes.start,e.nodes.end),n=!0),e.f|=lt,ei(e,t&&!n),Nr(e,0);var r=e.nodes&&e.nodes.t;if(r!==null)for(const o of r)o.stop();jo(e),e.f^=lt,e.f|=Se;var a=e.parent;a!==null&&a.first!==null&&Do(e),e.next=e.prev=e.teardown=e.ctx=e.deps=e.fn=e.nodes=e.ac=e.b=null}function Mo(e,t){for(;e!==null;){var n=e===t?null:Yt(e);e.remove(),e=n}}function Do(e){var t=e.parent,n=e.prev,r=e.next;n!==null&&(n.next=r),r!==null&&(r.prev=n),t!==null&&(t.first===e&&(t.first=r),t.last===e&&(t.last=n))}function Dr(e,t,n=!0){var r=[];e.f|=Pe,Fo(e,r,!0);var a=()=>{n&&Ke(e),t&&t()},o=r.length;if(o>0){var l=()=>--o||a();for(var s of r)s.out(l)}else a()}function Fo(e,t,n){if((e.f&Oe)===0){e.f^=Oe;var r=e.nodes&&e.nodes.t;if(r!==null)for(const s of r)(s.is_global||n)&&t.push(s);for(var a=e.first;a!==null;){var o=a.next;if((a.f&et)===0){var l=(a.f&bt)!==0||(a.f&me)!==0&&(e.f&_e)!==0;Fo(a,t,l?n:!1)}a=o}}}function Uo(e){e.f&=~Pe,Ho(e,!0)}function Ho(e,t){if((e.f&Pe)===0&&(e.f&Oe)!==0){e.f^=Oe,(e.f&Q)===0&&(Re(e,ie),$n.ensure().schedule(e));for(var n=e.first;n!==null;){var r=n.next,a=(n.f&bt)!==0||(n.f&me)!==0;Ho(n,a?t:!1),n=r}var o=e.nodes&&e.nodes.t;if(o!==null)for(const l of o)(l.is_global||t)&&l.in()}}function Vo(e,t){if(e.nodes)for(var n=e.nodes.start,r=e.nodes.end;n!==null;){var a=n===r?null:Yt(n);t.append(n),n=a}}function $l(e){let t=0,n=Pr(0),r;return()=>{Xa()&&(i(n),ga(()=>(t===0&&(r=jr(()=>e(()=>Lr(n)))),t+=1,()=>{Kt(()=>{t-=1,t===0&&(r==null||r(),r=void 0,Lr(n))})})))}}function zo(e){const t={get:n=>Tr(t.store)[n],set:(n,r)=>{typeof n=="string"?Object.assign(Tr(t.store),{[n]:r}):Object.assign(Tr(t.store),n),t.store.set(Tr(t.store))},store:ul(e)};return t}globalThis.$altcha=globalThis.$altcha||{algorithms:new Map,defaults:zo({}),i18n:zo({}),instances:new Set,plugins:new Set};const Rl={ariaLinkLabel:"Altcha (official website)",cancel:"Cancel",enterCode:"Enter code",enterCodeAria:"Enter code you hear. Press Space to play audio.",enterCodeFromImage:"To proceed, please enter the code from the image below.",error:"Verification failed. Try again later.",expired:"Verification expired. Try again.",footer:'Protected by <a href="https://altcha.org/" target="_blank" rel="noopener" aria-label="Altcha (official website, opens in new tab)">ALTCHA</a>',getAudioChallenge:"Get an audio challenge",label:"I'm not a robot",loading:"Loading...",reload:"Reload",verify:"Verify",verificationRequired:"Verification required!",verified:"Verified",verifying:"Verifying...",waitAlert:"Verifying... please wait."};globalThis.$altcha.i18n.set("en",Rl);const Il="5";typeof window<"u"&&((xs=window.__svelte??(window.__svelte={})).v??(xs.v=new Set)).add(Il);const Kn=Symbol("events"),Bo=new Set,ti=new Set;function Ko(e,t,n,r={}){function a(o){if(r.capture||ai.call(t,o),!o.cancelBubble)return sr(()=>n==null?void 0:n.call(this,o))}return e.startsWith("pointer")||e.startsWith("touch")||e==="wheel"?Kt(()=>{t.addEventListener(e,a,r)}):t.addEventListener(e,a,r),a}function De(e,t,n,r,a){var o={capture:r,passive:a},l=Ko(e,t,n,o);(t===document.body||t===window||t===document||t instanceof HTMLMediaElement)&&pa(()=>{t.removeEventListener(e,l,o)})}function ma(e,t,n){(t[Kn]??(t[Kn]={}))[e]=n}function ba(e){for(var t=0;t<e.length;t++)Bo.add(e[t]);for(var n of ti)n(e)}let ni=null,ri=!1;function ai(e){var w,V;var t=this,n=t.ownerDocument,r=e.type,a=((w=e.composedPath)==null?void 0:w.call(e))||[],o=a[0]||e.target;ni=e,ri||(ri=!0,setTimeout(()=>{ri=!1,ni=null}));var l=0,s=ni===e&&e[Kn];if(s){var f=a.indexOf(s);if(f!==-1&&(t===document||t===window)){e[Kn]=t;return}var u=a.indexOf(t);if(u===-1)return;f<=u&&(l=f)}if(o=a[l]||e.target,o!==t){T(e,"currentTarget",{configurable:!0,get(){return o||n}});var h=q,m=H;At(null),Jt(null);try{for(var g,p=[];o!==null&&o!==t;){try{var b=(V=o[Kn])==null?void 0:V[r];b!=null&&(!o.disabled||e.target===o)&&b.call(o,e)}catch(M){g?p.push(M):g=M}if(e.cancelBubble)break;l++,o=l<a.length?a[l]:null}if(g){for(let M of p)queueMicrotask(()=>{throw M});throw g}}finally{e[Kn]=t,delete e.currentTarget,At(h),Jt(m)}}}const ii=((ks=globalThis==null?void 0:globalThis.window)==null?void 0:ks.trustedTypes)&&globalThis.window.trustedTypes.createPolicy("svelte-trusted-html",{createHTML:e=>e});function Pl(e){return(ii==null?void 0:ii.createHTML(e))??e}function qo(e){var t=Va("template");return t.innerHTML=Pl(e.replaceAll("<!>","<!---->")),t.content}function _t(e,t){var n=H;n.nodes===null&&(n.nodes={start:e,end:t,a:null,t:null})}function Ce(e,t){var n=(t&Xs)!==0,r=(t&Qs)!==0,a,o=!e.startsWith("<!>");return()=>{if(U)return _t(z,null),z;a===void 0&&(a=qo(o?e:"<!>"+e),n||(a=ut(a)));var l=r||no?document.importNode(a,!0):a.cloneNode(!0);if(n){var s=ut(l),f=l.lastChild;_t(s,f)}else _t(l,l);return l}}function Ll(e,t,n="svg"){var r=!e.startsWith("<!>"),a=`<${n}>${r?e:"<!>"+e}</${n}>`,o;return()=>{if(U)return _t(z,null),z;if(!o){var l=qo(a),s=ut(l);o=ut(s)}var f=o.cloneNode(!0);return _t(f,f),f}}function oi(e,t){return Ll(e,t,"svg")}function wa(e=""){if(!U){var t=Gt(e+"");return _t(t,t),t}var n=z;return n.nodeType!==Cn?(n.before(n=Gt()),tt(n)):ca(n),_t(n,n),n}function Go(){if(U)return _t(z,null),z;var e=document.createDocumentFragment(),t=document.createComment(""),n=Gt();return e.append(t,n),_t(t,n),e}function Y(e,t){if(U){var n=H;((n.f&St)===0||n.nodes.end===null)&&(n.nodes.end=z),Un();return}e!==null&&e.before(t)}function Ol(e){return e.endsWith("capture")&&e!=="gotpointercapture"&&e!=="lostpointercapture"}const Nl=["beforeinput","click","change","dblclick","contextmenu","focusin","focusout","input","keydown","keyup","mousedown","mousemove","mouseout","mouseover","mouseup","pointerdown","pointermove","pointerout","pointerover","pointerup","touchend","touchmove","touchstart"];function jl(e){return Nl.includes(e)}const Ml={formnovalidate:"formNoValidate",ismap:"isMap",nomodule:"noModule",playsinline:"playsInline",readonly:"readOnly",defaultvalue:"defaultValue",defaultchecked:"defaultChecked",srcobject:"srcObject",novalidate:"noValidate",allowfullscreen:"allowFullscreen",disablepictureinpicture:"disablePictureInPicture",disableremoteplayback:"disableRemotePlayback"};function Dl(e){return e=e.toLowerCase(),Ml[e]??e}const Fl=["touchstart","touchmove"];function Ul(e){return Fl.includes(e)}var Hl=bt|Bt;function Vl(e,t,n,r){new zl(e,t,n,r)}class zl{constructor(t,n,r,a){D(this,de);N(this,"parent");N(this,"is_pending",!1);N(this,"transform_error");D(this,xt);D(this,Vr,U?z:null);D(this,$t);D(this,Yn);D(this,rt);D(this,kt,null);D(this,at,null);D(this,Et,null);D(this,nn,null);D(this,Wn,0);D(this,Ln,0);D(this,mr,!1);D(this,zr,new Set);D(this,Br,new Set);D(this,mn,null);D(this,Ca,$l(()=>(L(this,mn,Pr(d(this,Wn))),()=>{L(this,mn,null)})));var o;L(this,xt,t),L(this,$t,n),L(this,Yn,l=>{var s=H;s.b=this,s.f|=st,r(l)}),this.parent=H.b,this.transform_error=a??((o=this.parent)==null?void 0:o.transform_error)??(l=>l),L(this,rt,Mr(()=>{if(U){const l=d(this,Vr);Un();const s=l.data===Gi;if(l.data.startsWith(Yi)){const u=JSON.parse(l.data.slice(Yi.length));K(this,de,Ws).call(this,u)}else s?K(this,de,Zs).call(this):K(this,de,Ys).call(this)}else K(this,de,Bi).call(this)},Hl)),U&&L(this,xt,z)}defer_effect(t){oo(t,d(this,zr),d(this,Br))}is_rendered(){return!this.is_pending&&(!this.parent||this.parent.is_rendered())}has_pending_snippet(){return!!d(this,$t).pending}update_pending_count(t,n){K(this,de,Ki).call(this,t,n),L(this,Wn,d(this,Wn)+t),!(!d(this,mn)||d(this,mr))&&(L(this,mr,!0),Kt(()=>{L(this,mr,!1),d(this,mn)&&ha(d(this,mn),d(this,Wn))}))}get_effect_pending(){return d(this,Ca).call(this),i(d(this,mn))}error(t){if(!d(this,$t).onerror&&!d(this,$t).failed)throw t;R!=null&&R.is_fork?(d(this,kt)&&R.skip_effect(d(this,kt)),d(this,at)&&R.skip_effect(d(this,at)),d(this,Et)&&R.skip_effect(d(this,Et)),R.oncommit(()=>{K(this,de,qi).call(this,t)})):K(this,de,qi).call(this,t)}}xt=new WeakMap,Vr=new WeakMap,$t=new WeakMap,Yn=new WeakMap,rt=new WeakMap,kt=new WeakMap,at=new WeakMap,Et=new WeakMap,nn=new WeakMap,Wn=new WeakMap,Ln=new WeakMap,mr=new WeakMap,zr=new WeakMap,Br=new WeakMap,mn=new WeakMap,Ca=new WeakMap,de=new WeakSet,Ys=function(){try{L(this,kt,Qt(()=>d(this,Yn).call(this,d(this,xt))))}catch(t){this.error(t)}},Ws=function(t){const n=d(this,$t).failed,{reset:r,invoke_onerror:a}=K(this,de,zi).call(this,t);Kt(a),n&&L(this,Et,Qt(()=>{n(d(this,xt),()=>t,()=>r)}))},zi=function(t){var n=!1,r=!1;const a=()=>{if(n){ol();return}n=!0,r&&Cr(),d(this,Et)!==null&&Dr(d(this,Et),()=>{L(this,Et,null)}),K(this,de,La).call(this,()=>{K(this,de,Bi).call(this)})};return{reset:a,invoke_onerror:()=>{var l,s;try{r=!0,(s=(l=d(this,$t)).onerror)==null||s.call(l,t,a),r=!1}catch(f){Wt(f,d(this,rt)&&d(this,rt).parent)}}}},Zs=function(){const t=d(this,$t).pending;t&&(this.is_pending=!0,L(this,at,Qt(()=>t(d(this,xt)))),Kt(()=>{var n=L(this,nn,document.createDocumentFragment()),r=Gt(),a=!1;if(n.append(r),L(this,kt,K(this,de,La).call(this,()=>{try{return Qt(()=>d(this,Yn).call(this,r))}catch(o){try{this.error(o),a=!0}catch(l){Wt(l,d(this,rt).parent)}return null}})),d(this,kt)===null){L(this,nn,null),a&&K(this,de,ra).call(this,R);return}d(this,Ln)===0&&(d(this,xt).before(n),L(this,nn,null),Dr(d(this,at),()=>{L(this,at,null)}),K(this,de,ra).call(this,R))}))},Bi=function(){try{if(this.is_pending=this.has_pending_snippet(),L(this,Ln,0),L(this,Wn,0),L(this,kt,Qt(()=>{d(this,Yn).call(this,d(this,xt))})),d(this,Ln)>0){var t=L(this,nn,document.createDocumentFragment());Vo(d(this,kt),t);const n=d(this,$t).pending;L(this,at,Qt(()=>n(d(this,xt))))}else K(this,de,ra).call(this,R)}catch(n){this.error(n)}},ra=function(t){this.is_pending=!1,t.transfer_effects(d(this,zr),d(this,Br))},La=function(t){var n=H,r=q,a=Ye;Jt(d(this,rt)),At(d(this,rt)),rr(d(this,rt).ctx);try{return $n.ensure(),t()}finally{Jt(n),At(r),rr(a)}},Ki=function(t,n){var r;if(!this.has_pending_snippet()){this.parent&&K(r=this.parent,de,Ki).call(r,t,n);return}L(this,Ln,d(this,Ln)+t),d(this,Ln)===0&&(K(this,de,ra).call(this,n),d(this,at)&&Dr(d(this,at),()=>{L(this,at,null)}),d(this,nn)&&(d(this,xt).before(d(this,nn)),L(this,nn,null)))},qi=function(t){d(this,kt)&&(Ke(d(this,kt)),L(this,kt,null)),d(this,at)&&(Ke(d(this,at)),L(this,at,null)),d(this,Et)&&(Ke(d(this,Et)),L(this,Et,null)),U&&(tt(d(this,Vr)),Da(),tt(Fa()));let n=d(this,$t).failed;const r=a=>{const{reset:o,invoke_onerror:l}=K(this,de,zi).call(this,a);l(),n&&L(this,Et,K(this,de,La).call(this,()=>{try{return Qt(()=>{var s=H;s.b=this,s.f|=st,n(d(this,xt),()=>a,()=>o)})}catch(s){return Wt(s,d(this,rt).parent),null}}))};Kt(()=>{var a;try{a=this.transform_error(t)}catch(o){Wt(o,d(this,rt)&&d(this,rt).parent);return}a!==null&&typeof a=="object"&&typeof a.then=="function"?a.then(r,o=>Wt(o,d(this,rt)&&d(this,rt).parent)):r(a)})};function en(e,t){var n=t==null?"":typeof t=="object"?`${t}`:t;n!==(e[jn]??(e[jn]=e.nodeValue))&&(e[jn]=n,e.nodeValue=`${n}`)}function Yo(e,t){return Wo(e,t)}function Bl(e,t){Ha(),t.intro=t.intro??!1;const n=t.target,r=U,a=z;try{for(var o=ut(n);o&&(o.nodeType!==An||o.data!==ja);)o=Yt(o);if(!o)throw Dn;qt(!0),tt(o);const l=Wo(e,{...t,anchor:o});return qt(!1),l}catch(l){if(l instanceof Error&&l.message.split(`
`).some(s=>s.startsWith("https://svelte.dev/e/")))throw l;return l!==Dn&&console.warn("Failed to hydrate: ",l),t.recover===!1&&jt(),Ha(),sl(n),qt(!1),Yo(e,t)}finally{qt(r),tt(a)}}const ya=new Map;function Wo(e,{target:t,anchor:n,props:r={},events:a,context:o,intro:l=!0,transformError:s}){Ha();var f=void 0,u=Cl(()=>{var h=n??t.appendChild(Gt());Vl(h,{pending:()=>{}},p=>{fn({});var b=Ye;if(o&&(b.c=o),a&&(r.$$events=a),U&&_t(p,null),f=e(p,r)||Ma(),U&&(H.nodes.end=z,z===null||z.nodeType!==An||z.data!==Wi))throw Ar(),Dn;dn()},s);var m=new Set,g=p=>{for(var b=0;b<p.length;b++){var w=p[b];if(!m.has(w)){m.add(w);var V=Ul(w);for(const Ae of[t,document]){var M=ya.get(Ae);M===void 0&&(M=new Map,ya.set(Ae,M));var ee=M.get(w);ee===void 0?(Ae.addEventListener(w,ai,{passive:V}),M.set(w,1)):M.set(w,ee+1)}}}};return g(Le(Bo)),ti.add(g),()=>{var V;for(var p of m)for(const M of[t,document]){var b=ya.get(M),w=b.get(p);--w==0?(M.removeEventListener(p,ai),b.delete(p),b.size===0&&ya.delete(M)):b.set(p,w)}ti.delete(g),h!==n&&((V=h.parentNode)==null||V.removeChild(h))}});return si.set(f,u),f}let si=new WeakMap;function Kl(e,t){const n=si.get(e);return n?(si.delete(e),n(t)):Promise.resolve()}class _a{constructor(t,n=!0){N(this,"anchor");D(this,Ht,new Map);D(this,bn,new Map);D(this,Vt,new Map);D(this,Zn,new Set);D(this,Kr,!0);D(this,Aa,t=>{if(d(this,Ht).has(t)){var n=d(this,Ht).get(t),r=d(this,bn).get(n);if(r)Uo(r),d(this,Zn).delete(n);else{var a=d(this,Vt).get(n);a&&(Uo(a.effect),d(this,bn).set(n,a.effect),d(this,Vt).delete(n),a.fragment.lastChild.remove(),this.anchor.before(a.fragment),r=a.effect)}for(const[o,l]of d(this,Ht)){if(d(this,Ht).delete(o),o===t)break;const s=d(this,Vt).get(l);s&&(Ke(s.effect),d(this,Vt).delete(l))}for(const[o,l]of d(this,bn)){if(o===n||d(this,Zn).has(o))continue;const s=()=>{if(Array.from(d(this,Ht).values()).includes(o)){var u=document.createDocumentFragment();Vo(l,u),u.append(Gt()),d(this,Vt).set(o,{effect:l,fragment:u})}else Ke(l);d(this,Zn).delete(o),d(this,bn).delete(o)};d(this,Kr)||!r?(d(this,Zn).add(o),Dr(l,s,!1)):s()}}});D(this,ki,t=>{d(this,Ht).delete(t);const n=Array.from(d(this,Ht).values());for(const[r,a]of d(this,Vt))n.includes(r)||(Ke(a.effect),d(this,Vt).delete(r))});this.anchor=t,L(this,Kr,n)}ensure(t,n){var r=R;n&&!d(this,bn).has(t)&&!d(this,Vt).has(t)&&d(this,bn).set(t,Qt(()=>n(this.anchor))),d(this,Ht).set(r,t),U&&(this.anchor=z),d(this,Aa).call(this,r)}}Ht=new WeakMap,bn=new WeakMap,Vt=new WeakMap,Zn=new WeakMap,Kr=new WeakMap,Aa=new WeakMap,ki=new WeakMap;function ql(e,t,...n){var r=new _a(e);Mr(()=>{const a=t()??null;r.ensure(a,a&&(o=>a(o,...n)))},bt)}function li(e){Ye===null&&oa(),dt(()=>{const t=jr(e);if(typeof t=="function")return t})}function Fe(e,t,n=!1){var r;U&&(r=z,Un());var a=new _a(e),o=n?bt:0;function l(s,f){if(U){var u=Qi(r);if(s!==parseInt(u.substring(1))){var h=Fa();tt(h),a.anchor=h,qt(!1),a.ensure(s,f),qt(!0);return}}a.ensure(s,f)}Mr(()=>{var s=!1;t((f,u=0)=>{s=!0,l(u,f)}),s||l(-1,null)},o)}const Gl=Symbol("NaN");function Yl(e,t,n){U&&Un();var r=new _a(e);Mr(()=>{var a=t();a!==a&&(a=Gl),r.ensure(a,n)})}function Zo(e,t,n=!1,r=!1,a=!1,o=!1){var l=e,s="";if(n){var f=e;U&&(l=tt(ut(f)))}We(()=>{var u=H;if(s===(s=t()??"")){U&&Un();return}if(n&&!U){u.nodes=null,f.innerHTML=s,s!==""&&_t(ut(f),f.lastChild);return}if(u.nodes!==null&&(Mo(u.nodes.start,u.nodes.end),u.nodes=null),s!==""){if(U){z.data;for(var h=Un(),m=h;h!==null&&(h.nodeType!==An||h.data!=="");)m=h,h=Yt(h);if(h===null)throw Ar(),Dn;_t(z,m),l=tt(h);return}var g=r?el:a?tl:void 0,p=Va(r?"svg":a?"math":"template",g);p.innerHTML=s;var b=r||a?p:p.content;if(_t(ut(b),b.lastChild),r||a)for(;ut(b);)l.before(ut(b));else l.before(b)}})}function Wl(e,t,n){var r;U&&(r=z,Un());var a=new _a(e);Mr(()=>{var o=t()??null;if(U){var l=Qi(r),s=l===ja,f=o!==null;if(s!==f){var u=Fa();tt(u),a.anchor=u,qt(!1),a.ensure(o,o&&(h=>n(h,o))),qt(!0);return}}a.ensure(o,o&&(h=>n(h,o)))},bt)}function Zl(e,t){var n=void 0,r;No(()=>{n!==(n=t())&&(r&&(Ke(r),r=null),n&&(r=Qt(()=>{Qa(()=>n(e))})))})}function Jo(e){var t,n,r="";if(typeof e=="string"||typeof e=="number")r+=e;else if(typeof e=="object")if(Array.isArray(e)){var a=e.length;for(t=0;t<a;t++)e[t]&&(n=Jo(e[t]))&&(r&&(r+=" "),r+=n)}else for(n in e)e[n]&&(r&&(r+=" "),r+=n);return r}function Jl(){for(var e,t,n=0,r="",a=arguments.length;n<a;n++)(e=arguments[n])&&(t=Jo(e))&&(r&&(r+=" "),r+=t);return r}function Xl(e){return typeof e=="object"?Jl(e):e??""}const Xo=[...` 	
\r\f \v\uFEFF`];function Ql(e,t,n){var r=e==null?"":""+e;if(n){for(var a of Object.keys(n))if(n[a])r=r?r+" "+a:a;else if(r.length)for(var o=a.length,l=0;(l=r.indexOf(a,l))>=0;){var s=l+o;(l===0||Xo.includes(r[l-1]))&&(s===r.length||Xo.includes(r[s]))?r=(l===0?"":r.substring(0,l))+r.substring(s+1):l=s}}return r===""?null:r}function Qo(e,t=!1){var n=t?" !important;":";",r="";for(var a of Object.keys(e)){var o=e[a];o!=null&&o!==""&&(r+=" "+a+": "+o+n)}return r}function ci(e){return e[0]!=="-"||e[1]!=="-"?e.toLowerCase():e}function ec(e,t){if(t){var n="",r,a;if(Array.isArray(t)?(r=t[0],a=t[1]):r=t,e){e=String(e).replaceAll(/\/\*.*?\*\//g,"").trim();var o=!1,l=0,s=!1,f=[];r&&f.push(...Object.keys(r).map(ci)),a&&f.push(...Object.keys(a).map(ci));var u=0,h=-1;const w=e.length;for(var m=0;m<w;m++){var g=e[m];if(s?g==="/"&&e[m-1]==="*"&&(s=!1):o?o===g&&(o=!1):g==="/"&&e[m+1]==="*"?s=!0:g==='"'||g==="'"?o=g:g==="("?l++:g===")"&&l--,!s&&o===!1&&l===0){if(g===":"&&h===-1)h=m;else if(g===";"||m===w-1){if(h!==-1){var p=ci(e.substring(u,h).trim());if(!f.includes(p)){g!==";"&&m++;var b=e.substring(u,m).trim();n+=" "+b+";"}}u=m+1,h=-1}}}}return r&&(n+=Qo(r)),a&&(n+=Qo(a,!0)),n=n.trim(),n===""?null:n}return e==null?null:String(e)}function tc(e,t,n,r,a,o){var l=e[kn];if(U||l!==n||l===void 0){var s=Ql(n,r,o);(!U||s!==e.getAttribute("class"))&&(s==null?e.removeAttribute("class"):t?e.className=s:e.setAttribute("class",s)),e[kn]=n}else if(o&&a!==o)for(var f in o){var u=!!o[f];(a==null||u!==!!a[f])&&e.classList.toggle(f,u)}return o}function ui(e,t={},n,r){for(var a in n){var o=n[a];t[a]!==o&&(n[a]==null?e.style.removeProperty(a):e.style.setProperty(a,o,r))}}function nc(e,t,n,r){var a=e[tr];if(U||a!==t){var o=ec(t,r);(!U||o!==e.getAttribute("style"))&&(o==null?e.removeAttribute("style"):e.style.cssText=o),e[tr]=t}else r&&(Array.isArray(r)?(ui(e,n==null?void 0:n[0],r[0]),ui(e,n==null?void 0:n[1],r[1],"important")):ui(e,n,r));return r}function es(e,t){t?e.hasAttribute("selected")||e.setAttribute("selected",""):e.removeAttribute("selected")}function ts(e,t){var n=!("__defaultValue"in e);!n&&e.__defaultValue===t||(e.__defaultValue=t,ns(e,!n||"__value"in e))}function ns(e,t){var n=e.__defaultValue,r=e.multiple,a=r?n??[]:null;if(!(r&&!E(a))){var o=e.selectedIndex,l=t&&r?new Set(e.selectedOptions):null;for(var s of e.options){var f=di(s);es(s,r?a.includes(f):to(f,n))}if(t)if(l!==null)for(s of e.options){var u=l.has(s);s.selected!==u&&(s.selected=u)}else e.selectedIndex!==o&&(e.selectedIndex=o)}}function fi(e,t,n=!1){if(e.multiple){if(t==null)return;if(!E(t))return il();for(var r of e.options)r.selected=t.includes(di(r));return}for(r of e.options){var a=di(r);if(to(a,t)){r.selected=!0;return}}(!n||t!==void 0)&&(e.selectedIndex=-1)}function rc(e){var t=new MutationObserver(n=>{n.every(ac)||("__defaultValue"in e&&ns(e,!1),"__value"in e&&fi(e,e.__value))});t.observe(e,{childList:!0,subtree:!0,attributes:!0,attributeFilter:["value"]}),pa(()=>{t.disconnect()})}function di(e){return"__value"in e?e.__value:e.value}function ac(e){if(e.target.closest("selectedcontent")!==null)return!0;if(e.type==="childList"){var t=[...e.addedNodes,...e.removedNodes];return t.length>0&&t.every(n=>n.nodeName==="SELECTEDCONTENT")}return!1}const Fr=Symbol("class"),Ur=Symbol("style"),rs=Symbol("is custom element"),as=Symbol("is html"),ic=Sn?"link":"LINK",is=Sn?"input":"INPUT",oc=Sn?"option":"OPTION",os=Sn?"select":"SELECT",sc=Sn?"progress":"PROGRESS";function hi(e){if(U){var t=!1,n=()=>{if(!t){if(t=!0,e.hasAttribute("value")){var r=e.value;ne(e,"value",null),e.value=r}if(e.hasAttribute("checked")){var a=e.checked;ne(e,"checked",null),e.checked=a}}};e[Mn]=n,Kt(n),uo()}}function lc(e,t){var n=vi(e);n.value===(n.value=t??void 0)||e.value===t&&(t!==0||e.nodeName!==sc)||(e.value=t??"")}function ne(e,t,n,r){var a=vi(e);U&&(a[t]=e.getAttribute(t),t==="src"||t==="srcset"||t==="href"&&e.nodeName===ic)||a[t]!==(a[t]=n)&&(t==="loading"&&(e[kr]=n),n==null?e.removeAttribute(t):typeof n!="string"&&ls(e).has(t)?e[t]=n:e.setAttribute(t,n))}function cc(e,t,n,r,a=!1,o=!1){U&&a&&e.nodeName===is&&("defaultValue"in n||"defaultChecked"in n||hi(e));var l=vi(e),s=l[rs],f=!l[as];let u=U&&s;u&&qt(!1);var h=t||{},m=e.nodeName===oc,g=e.nodeName===os;for(var p in t)!(p in n)&&p[0]+p[1]!=="$$"&&(n[p]=null);n.class?n.class=Xl(n.class):n[Fr]&&(n.class=null),n[Ur]&&(n.style??(n.style=null));var b=ls(e);if(e.nodeName===is&&"type"in n&&("value"in n||"__value"in n)){var w=n.type;(w!==h.type||w===void 0&&e.hasAttribute("type"))&&(h.type=w,ne(e,"type",w))}for(const re in n){let P=n[re];if(m&&re==="value"&&P==null){e.value=e.__value="",h[re]=P;continue}if(re==="class"){var V=e.namespaceURI==="http://www.w3.org/1999/xhtml";tc(e,V,P,r,t==null?void 0:t[Fr],n[Fr]),h[re]=P,h[Fr]=n[Fr];continue}if(re==="style"){nc(e,P,t==null?void 0:t[Ur],n[Ur]),h[re]=P,h[Ur]=n[Ur];continue}var M=h[re];if(!(P===M&&!(P===void 0&&e.hasAttribute(re)))){h[re]=P;var ee=re[0]+re[1];if(ee!=="$$")if(ee==="on"){const be={},Je="$$"+re;let B=re.slice(2);var Ae=jl(B);if(Ol(B)&&(B=B.slice(0,-7),be.capture=!0),!Ae&&M){if(P!=null)continue;e.removeEventListener(B,h[Je],be),h[Je]=null}if(Ae)ma(B,e,P),ba([B]);else if(P!=null){let Ue=function(It){h[re].call(this,It)};h[Je]=Ko(B,e,Ue,be)}}else if(re==="style")ne(e,re,P);else if(re==="autofocus")dl(e,!!P);else if(!s&&(re==="__value"||re==="value"&&P!=null))e.value=e.__value=P;else if(re==="selected"&&m)es(e,P);else{var W=re;f||(W=Dl(W));var Ze=W==="defaultValue"||W==="defaultChecked";if(g&&W==="defaultValue")continue;if(P==null&&!s&&!Ze)if(l[re]=null,W==="value"||W==="checked"){let be=e;const Je=t===void 0;if(W==="value"){let B=be.defaultValue;be.removeAttribute(W),be.defaultValue=B,be.value=be.__value=Je?B:null}else{let B=be.defaultChecked;be.removeAttribute(W),be.defaultChecked=B,be.checked=Je?B:!1}}else e.removeAttribute(re);else Ze||(s||typeof P!="string")&&b.has(W)?(e[W]=P,W in l&&(l[W]=Ne)):typeof P!="function"&&ne(e,W,P)}}}return u&&qt(!0),h}function xa(e,t,n=[],r=[],a=[],o,l=!1,s=!1){fo(a,n,r,f=>{var u=void 0,h={},m=e.nodeName===os,g=!1;if(No(()=>{var b=t(...f.map(i)),w=cc(e,u,b,o,l,s);if(g&&m){var V=e;"defaultValue"in b&&ts(V,b.defaultValue),"value"in b&&fi(V,b.value)}for(let ee of Object.getOwnPropertySymbols(h))b[ee]||Ke(h[ee]);for(let ee of Object.getOwnPropertySymbols(b)){var M=b[ee];ee.description===nl&&(!u||M!==u[ee])&&(h[ee]&&Ke(h[ee]),h[ee]=Qt(()=>Zl(e,()=>M))),w[ee]=M}u=w}),m){var p=e;Qa(()=>{var b=u;"defaultValue"in b&&ts(p,b.defaultValue),fi(p,b.value,!0),rc(p)})}g=!0})}function vi(e){return e[er]??(e[er]={[rs]:e.nodeName.includes("-"),[as]:e.namespaceURI===Zi})}var ss=new Map;function ls(e){var t=e.getAttribute("is")||e.nodeName,n=ss.get(t);if(n)return n;ss.set(t,n=new Set);for(var r,a=e,o=Element.prototype;o!==a;){r=le(a);for(var l in r)r[l].set&&l!=="innerHTML"&&l!=="textContent"&&l!=="innerText"&&n.add(l);a=he(a)}return n}function uc(e,t,n=t){var r=new WeakSet;hl(e,"input",async a=>{var o=a?e.defaultValue:e.value;if(o=pi(e)?gi(o):o,n(o),R!==null&&r.add(R),await Bn(),o!==(o=t())){var l=e.selectionStart,s=e.selectionEnd,f=e.value.length;if(e.value=o??"",s!==null){var u=e.value.length;l===s&&s===f&&u>f?(e.selectionStart=u,e.selectionEnd=u):(e.selectionStart=l,e.selectionEnd=Math.min(s,u))}}}),(U&&e.defaultValue!==e.value||jr(t)==null&&e.value)&&(n(pi(e)?gi(e.value):e.value),R!==null&&r.add(R)),ga(()=>{var a=t();if(e===document.activeElement){var o=R;if(r.has(o))return}pi(e)&&a===gi(e.value)||e.type==="date"&&!a&&!e.value||a!==e.value&&(e.value=a??"")})}function pi(e){var t=e.type;return t==="number"||t==="range"}function gi(e){return e===""?null:+e}function mi(e,t){return e===t||(e==null?void 0:e[cn])===t}function Rn(e=Ma(),t,n,r){var a=Ye.r,o=H;return Qa(()=>{var l,s;return ga(()=>{l=s,s=[],jr(()=>{mi(n(...s),e)||(t(e,...s),l&&mi(n(...l),e)&&t(null,...l))})}),()=>{let f=o;for(;f!==a&&f.parent!==null&&f.parent.f&lt;)f=f.parent;const u=()=>{s&&mi(n(...s),e)&&t(null,...s)},h=f.teardown;f.teardown=()=>{u(),h==null||h()}}}),e}const fc={get(e,t){if(!e.exclude.has(t))return e.props[t]},set(e,t){return!1},getOwnPropertyDescriptor(e,t){if(!e.exclude.has(t)&&t in e.props)return{enumerable:!0,configurable:!0,value:e.props[t]}},has(e,t){return e.exclude.has(t)?!1:t in e.props},ownKeys(e){return Reflect.ownKeys(e.props).filter(t=>!e.exclude.has(t))}};function ka(e,t,n){return new Proxy({props:e,exclude:t},fc)}function ke(e,t,n,r){var a=r,o=!0,l=()=>(o&&(o=!1,a=r),a),s;s=e[t],s===void 0&&r!==void 0&&(s=l());var f;f=()=>{var g=e[t];return g===void 0?l():(o=!0,g)};var u=!1,h=Ka(()=>(u=!1,f())),m=H;return(function(g,p){if(arguments.length>0){const b=p?i(h):g;return A(h,b),u=!0,a!==void 0&&(a=b),g}return vn&&u||(m.f&Se)!==0?h.v:i(h)})}function dc(e){return new hc(e)}class hc{constructor(t){D(this,wn);D(this,Rt);var o;var n=new Map,r=(l,s)=>{var f=xo(s,!1,!1);return n.set(l,f),f};const a=new Proxy({...t.props||{},$$events:{}},{get(l,s){return i(n.get(s)??r(s,Reflect.get(l,s)))},has(l,s){return s===aa?!0:(i(n.get(s)??r(s,Reflect.get(l,s))),Reflect.has(l,s))},set(l,s,f){return A(n.get(s)??r(s,f),f),Reflect.set(l,s,f)}});L(this,Rt,(t.hydrate?Bl:Yo)(t.component,{target:t.target,anchor:t.anchor,props:a,context:t.context,intro:t.intro??!1,recover:t.recover,transformError:t.transformError})),(!((o=t==null?void 0:t.props)!=null&&o.$$host)||t.sync===!1)&&ve(),L(this,wn,a.$$events);for(const l of Object.keys(d(this,Rt)))l==="$set"||l==="$destroy"||l==="$on"||T(this,l,{get(){return d(this,Rt)[l]},set(s){d(this,Rt)[l]=s},enumerable:!0});d(this,Rt).$set=l=>{Object.assign(a,l)},d(this,Rt).$destroy=()=>{Kl(d(this,Rt))}}$set(t){d(this,Rt).$set(t)}$on(t,n){d(this,wn)[t]=d(this,wn)[t]||[];const r=(...a)=>n.call(this,...a);return d(this,wn)[t].push(r),()=>{d(this,wn)[t]=d(this,wn)[t].filter(a=>a!==r)}}$destroy(){d(this,Rt).$destroy()}}wn=new WeakMap,Rt=new WeakMap;let cs=class{};typeof HTMLElement=="function"&&(cs=class extends HTMLElement{constructor(t,n,r){super();N(this,"$$ctor");N(this,"$$s");N(this,"$$c");N(this,"$$cn",!1);N(this,"$$d",{});N(this,"$$r",!1);N(this,"$$p_d",{});N(this,"$$l",{});N(this,"$$l_u",new Map);N(this,"$$me");N(this,"$$shadowRoot",null);this.$$ctor=t,this.$$s=n,r&&(this.$$shadowRoot=this.attachShadow(r))}addEventListener(t,n,r){if(this.$$l[t]=this.$$l[t]||[],this.$$l[t].push(n),this.$$c){const a=this.$$c.$on(t,n);this.$$l_u.set(n,a)}super.addEventListener(t,n,r)}removeEventListener(t,n,r){if(super.removeEventListener(t,n,r),this.$$c){const a=this.$$l_u.get(n);a&&(a(),this.$$l_u.delete(n))}}async connectedCallback(){if(this.$$cn=!0,!this.$$c){let t=function(a){return o=>{const l=Va("slot");a!=="default"&&(l.name=a),Y(o,l)}};if(await Promise.resolve(),!this.$$cn||this.$$c)return;const n={},r=vc(this);for(const a of this.$$s)a in r&&(a==="default"&&!this.$$d.children?(this.$$d.children=t(a),n.default=!0):n[a]=t(a));for(const a of this.attributes){const o=this.$$g_p(a.name);o in this.$$d||(this.$$d[o]=Ea(o,a.value,this.$$p_d,"toProp"))}for(const a in this.$$p_d)!(a in this.$$d)&&this[a]!==void 0&&(this.$$d[a]=this[a],delete this[a]);this.$$c=dc({component:this.$$ctor,target:this.$$shadowRoot||this,props:{...this.$$d,$$slots:n,$$host:this}}),this.$$me=Sl(()=>{ga(()=>{var a;this.$$r=!0;for(const o of Me(this.$$c)){if(!((a=this.$$p_d[o])!=null&&a.reflect))continue;this.$$d[o]=this.$$c[o];const l=Ea(o,this.$$d[o],this.$$p_d,"toAttribute");l==null?this.removeAttribute(this.$$p_d[o].attribute||o):this.setAttribute(this.$$p_d[o].attribute||o,l)}this.$$r=!1})});for(const a in this.$$l)for(const o of this.$$l[a]){const l=this.$$c.$on(a,o);this.$$l_u.set(o,l)}this.$$l={}}}attributeChangedCallback(t,n,r){var a;this.$$r||(t=this.$$g_p(t),this.$$d[t]=Ea(t,r,this.$$p_d,"toProp"),(a=this.$$c)==null||a.$set({[t]:this.$$d[t]}))}disconnectedCallback(){this.$$cn=!1,Promise.resolve().then(()=>{!this.$$cn&&this.$$c&&(this.$$c.$destroy(),this.$$me(),this.$$c=void 0)})}$$g_p(t){return Me(this.$$p_d).find(n=>this.$$p_d[n].attribute===t||!this.$$p_d[n].attribute&&n.toLowerCase()===t)||t}});function Ea(e,t,n,r){var o;const a=(o=n[e])==null?void 0:o.type;if(t=a==="Boolean"&&typeof t!="boolean"?t!=null:t,!r||!n[e])return t;if(r==="toAttribute")switch(a){case"Object":case"Array":return t==null?null:JSON.stringify(t);case"Boolean":return t?"":null;case"Number":return t??null;default:return t}else switch(a){case"Object":case"Array":return t&&JSON.parse(t);case"Boolean":return t;case"Number":return t!=null?+t:t;default:return t}}function vc(e){const t={};return e.childNodes.forEach(n=>{t[n.slot||"default"]=!0}),t}function In(e,t,n,r,a,o){let l=class extends cs{constructor(){super(e,n,a),this.$$p_d=t}static get observedAttributes(){return Me(t).map(s=>(t[s].attribute||s).toLowerCase())}};return Me(t).forEach(s=>{T(l.prototype,s,{get(){return this.$$c&&s in this.$$c?this.$$c[s]:this.$$d[s]},set(f){var m;f=Ea(s,f,t),this.$$d[s]=f;var u=this.$$c;if(u){var h=(m=ye(u,s))==null?void 0:m.get;h?u[s]=f:u.$set({[s]:f})}}})}),r.forEach(s=>{T(l.prototype,s,{get(){var f;return(f=this.$$c)==null?void 0:f[s]}})}),e.element=l,l}var pc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),gc=Ce('<div class="altcha-checkbox"><input/> <svg aria-hidden="true" width="12" height="9" viewBox="0 0 12 9"><polyline points="1 5 4 8 11 1"></polyline></svg> <div class="altcha-spinner altcha-checkbox-spinner" aria-hidden="true"></div></div>');function us(e,t){fn(t,!0);let n=ke(t,"loading"),r=ka(t,pc),a;function o(){a==null||a.click()}var l={get loading(){return n()},set loading(h){n(h),ve()}},s=gc(),f=He(s);xa(f,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),Rn(f,h=>a=h,()=>a);var u=xe(f,2);return Da(2),je(s),We(()=>ne(s,"data-loading",n())),ma("click",u,o),Y(e,s),dn(l)}ba(["click"]),In(us,{loading:{}},[],[],{mode:"open"});var mc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),bc=Ce('<div class="altcha-checkbox-native"><input/> <div class="altcha-spinner altcha-checkbox-native-spinner"></div></div>');function fs(e,t){fn(t,!0);let n=ke(t,"loading"),r=ka(t,mc);var a={get loading(){return n()},set loading(s){n(s),ve()}},o=bc(),l=He(o);return xa(l,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),Da(2),je(o),We(()=>ne(o,"data-loading",n())),Y(e,o),dn(a)}In(fs,{loading:{}},[],[],{mode:"open"});var wc=Ce('<div><a target="_blank" rel="noopener" class="altcha-logo" aria-hidden="true" tabindex="-1"><svg width="22" height="22" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M2.33955 16.4279C5.88954 20.6586 12.1971 21.2105 16.4279 17.6604C18.4699 15.947 19.6548 13.5911 19.9352 11.1365L17.9886 10.4279C17.8738 12.5624 16.909 14.6459 15.1423 16.1284C11.7577 18.9684 6.71167 18.5269 3.87164 15.1423C1.03163 11.7577 1.4731 6.71166 4.8577 3.87164C8.24231 1.03162 13.2883 1.4731 16.1284 4.8577C16.9767 5.86872 17.5322 7.02798 17.804 8.2324L19.9522 9.01429C19.7622 7.07737 19.0059 5.17558 17.6604 3.57212C14.1104 -0.658624 7.80283 -1.21043 3.57212 2.33956C-0.658625 5.88958 -1.21046 12.1971 2.33955 16.4279Z" fill="currentColor"></path><path d="M3.57212 2.33956C1.65755 3.94607 0.496389 6.11731 0.12782 8.40523L2.04639 9.13961C2.26047 7.15832 3.21057 5.25375 4.8577 3.87164C8.24231 1.03162 13.2883 1.4731 16.1284 4.8577L13.8302 6.78606L19.9633 9.13364C19.7929 7.15555 19.0335 5.20847 17.6604 3.57212C14.1104 -0.658624 7.80283 -1.21043 3.57212 2.33956Z" fill="currentColor"></path><path d="M7 10H5C5 12.7614 7.23858 15 10 15C12.7614 15 15 12.7614 15 10H13C13 11.6569 11.6569 13 10 13C8.3431 13 7 11.6569 7 10Z" fill="currentColor"></path></svg></a></div>');function bi(e,t){fn(t,!0);let n=ke(t,"strings");const r="https://altcha.org";var a={get strings(){return n()},set strings(s){n(s),ve()}},o=wc(),l=He(o);return ne(l,"href",r),je(o),We(()=>ne(l,"aria-label",n().ariaLinkLabel)),Y(e,o),dn(a)}In(bi,{strings:{}},[],[],{mode:"open"});var yc=Ce('<div class="altcha-footer"><p></p> <!></div>');function wi(e,t){fn(t,!0);let n=ke(t,"logo"),r=ke(t,"strings");var a={get logo(){return n()},set logo(u){n(u),ve()},get strings(){return r()},set strings(u){r(u),ve()}},o=yc(),l=He(o);Zo(l,()=>r().footer,!0),je(l);var s=xe(l,2);{var f=u=>{bi(u,{get strings(){return r()}})};Fe(s,u=>{n()&&u(f)})}return je(o),Y(e,o),dn(a)}In(wi,{logo:{},strings:{}},[],[],{mode:"open"});var _c=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),xc=Ce('<div class="altcha-switch"><input/>  <div class="altcha-switch-toggle"><div class="altcha-spinner altcha-switch-spinner"></div></div></div>');function ds(e,t){fn(t,!0);let n=ke(t,"loading"),r=ka(t,_c),a;function o(){a==null||a.click()}var l={get loading(){return n()},set loading(h){n(h),ve()}},s=xc(),f=He(s);xa(f,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),Rn(f,h=>a=h,()=>a);var u=xe(f,2);return je(s),We(()=>ne(s,"data-loading",n())),ma("click",u,o),Y(e,s),dn(l)}ba(["click"]),In(ds,{loading:{}},[],[],{mode:"open"});var qe=(e=>(e.ERROR="error",e.LOADING="loading",e.PLAYING="playing",e.PAUSED="paused",e.READY="ready",e))(qe||{}),hs=(e=>(e.SHA_256="SHA-256",e.SHA_384="SHA-384",e.SHA_512="SHA-512",e))(hs||{}),oe=(e=>(e.CODE="code",e.ERROR="error",e.VERIFIED="verified",e.VERIFYING="verifying",e.UNVERIFIED="unverified",e.EXPIRED="expired",e))(oe||{}),kc=Ce('<div class="altcha-code-challenge-title"> </div>'),Ec=Ce('<div class="altcha-spinner"></div>'),Sc=oi('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M12.8659 3.00017L22.3922 19.5002C22.6684 19.9785 22.5045 20.5901 22.0262 20.8662C21.8742 20.954 21.7017 21.0002 21.5262 21.0002H2.47363C1.92135 21.0002 1.47363 20.5525 1.47363 20.0002C1.47363 19.8246 1.51984 19.6522 1.60761 19.5002L11.1339 3.00017C11.41 2.52187 12.0216 2.358 12.4999 2.63414C12.6519 2.72191 12.7782 2.84815 12.8659 3.00017ZM10.9999 16.0002V18.0002H12.9999V16.0002H10.9999ZM10.9999 9.00017V14.0002H12.9999V9.00017H10.9999Z"></path></svg>'),Cc=oi('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M15 7C15 6.44772 15.4477 6 16 6C16.5523 6 17 6.44772 17 7V17C17 17.5523 16.5523 18 16 18C15.4477 18 15 17.5523 15 17V7ZM7 7C7 6.44772 7.44772 6 8 6C8.55228 6 9 6.44772 9 7V17C9 17.5523 8.55228 18 8 18C7.44772 18 7 17.5523 7 17V7Z"></path></svg>'),Ac=oi('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M4 12H7C8.10457 12 9 12.8954 9 14V19C9 20.1046 8.10457 21 7 21H4C2.89543 21 2 20.1046 2 19V12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12V19C22 20.1046 21.1046 21 20 21H17C15.8954 21 15 20.1046 15 19V14C15 12.8954 15.8954 12 17 12H20C20 7.58172 16.4183 4 12 4C7.58172 4 4 7.58172 4 12Z"></path></svg>'),Tc=Ce('<button type="button" class="altcha-button altcha-button-secondary"><!></button>'),$c=Ce('<audio hidden="" autoplay=""></audio>'),Rc=Ce('<div class="altcha-code-challenge"><form data-code-challenge="true"><!> <div class="altcha-code-challenge-text"> </div> <img class="altcha-code-challenge-image" alt=""/> <div class="altcha-code-challenge-row"><input type="text" class="altcha-input" autocomplete="off" name="" required=""/> <!> <button type="button" class="altcha-button altcha-button-secondary"><svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M2 12C2 17.5228 6.47715 22 12 22C17.5228 22 22 17.5228 22 12C22 6.47715 17.5228 2 12 2V4C16.4183 4 20 7.58172 20 12C20 16.4183 16.4183 20 12 20C7.58172 20 4 16.4183 4 12C4 9.25022 5.38734 6.82447 7.50024 5.38451L7.5 8H9.5V2L3.5 2V4L5.99918 3.99989C3.57075 5.82434 2 8.72873 2 12Z"></path></svg></button></div> <div class="altcha-code-challenge-buttons"><button type="submit" class="altcha-button"> </button> <button type="button" class="altcha-button altcha-button-secondary"> </button></div></form> <!></div>');function vs(e,t){fn(t,!0);let n=ke(t,"audioUrl"),r=ke(t,"codeChallenge"),a=ke(t,"config"),o=ke(t,"imageUrl"),l=ke(t,"onCancel"),s=ke(t,"onReload"),f=ke(t,"onSubmit"),u=ke(t,"strings"),h=G(void 0),m=G(void 0),g=G(void 0),p=G(!1),b=G(""),w=G(!1);li(()=>(a().disableAutoFocus||Bn().then(()=>{var C;(C=i(g))==null||C.focus()}),()=>{i(m)&&(i(m).pause(),A(m,void 0))}));function V(){A(h,qe.PAUSED,!0)}function M(C){A(h,qe.ERROR,!0)}function ee(){A(h,qe.READY,!0)}function Ae(){A(h,qe.LOADING,!0)}function W(){A(h,qe.PLAYING,!0)}function Ze(){A(h,qe.PAUSED,!0)}function re(C){var se;C.code==="Space"?(C.preventDefault(),C.stopPropagation(),Je()):C.code==="Escape"&&(C.preventDefault(),C.stopPropagation(),(se=l())==null||se())}function P(C){var se;C.preventDefault(),C.stopPropagation(),(se=f())==null||se(i(b))}function be(C){C.play().catch(se=>{if(!(se instanceof DOMException&&se.name==="AbortError"))throw se})}function Je(){i(m)?i(h)===qe.LOADING||(i(m).paused?(n()&&i(m).src!==n()&&(i(m).src=n()),i(m).currentTime=0,be(i(m))):i(m).pause()):(A(w,!0),requestAnimationFrame(()=>{i(m)&&n()&&(i(m).src=n(),be(i(m)))}))}var B={get audioUrl(){return n()},set audioUrl(C){n(C),ve()},get codeChallenge(){return r()},set codeChallenge(C){r(C),ve()},get config(){return a()},set config(C){a(C),ve()},get imageUrl(){return o()},set imageUrl(C){o(C),ve()},get onCancel(){return l()},set onCancel(C){l(C),ve()},get onReload(){return s()},set onReload(C){s(C),ve()},get onSubmit(){return f()},set onSubmit(C){f(C),ve()},get strings(){return u()},set strings(C){u(C),ve()}},Ue=Rc(),It=He(Ue),vt=He(It);{var Pt=C=>{var se=kc(),Xn=ir(se,!0);We(()=>en(Xn,u().verificationRequired)),Y(C,se)};Fe(vt,C=>{a().codeChallengeDisplay!=="standard"&&C(Pt)})}var Ee=xe(vt,2),yn=ir(Ee,!0),$=xe(Ee,2),Ve=xe($,2),pe=He(Ve);hi(pe),pe.disabled=i(p),Rn(pe,C=>A(g,C),()=>i(g));var _=xe(pe,2);{var qr=C=>{var se=Tc(),Xn=He(se);{var Jr=it=>{var an=Ec();Y(it,an)},Ei=it=>{var an=Sc();Y(it,an)},Si=it=>{var an=Cc();Y(it,an)},Ci=it=>{var an=Ac();Y(it,an)};Fe(Xn,it=>{i(h)===qe.LOADING?it(Jr):i(h)===qe.ERROR?it(Ei,1):i(h)===qe.PLAYING?it(Si,2):it(Ci,-1)})}je(se),We(()=>{ne(se,"title",u().getAudioChallenge),se.disabled=i(h)===qe.LOADING||i(h)===qe.ERROR,ne(se,"aria-label",i(h)===qe.LOADING?u().loading:u().getAudioChallenge)}),De("click",se,()=>Je(),!0),Y(C,se)};Fe(_,C=>{r().audio&&C(qr)})}var Gr=xe(_,2);je(Ve);var rn=xe(Ve,2),Yr=He(rn),Ta=ir(Yr,!0),Jn=xe(Yr,2),Wr=ir(Jn,!0);je(rn),je(It);var Zr=xe(It,2);{var pt=C=>{var se=$c();Rn(se,Xn=>A(m,Xn),()=>i(m)),De("error",se,M),De("loadstart",se,Ae),De("canplay",se,ee),De("pause",se,Ze),De("playing",se,W),De("ended",se,V),Y(C,se)};Fe(Zr,C=>{i(w)&&C(pt)})}return je(Ue),We(()=>{en(yn,u().enterCodeFromImage),ne($,"src",o()),ne(pe,"minlength",r().length||1),ne(pe,"maxlength",r().length),ne(pe,"placeholder",u().enterCode),ne(pe,"aria-label",i(h)===qe.LOADING?u().loading:i(h)===qe.PLAYING?"":u().enterCodeAria),ne(pe,"aria-live",i(h)?"assertive":"polite"),ne(pe,"aria-busy",i(h)===qe.LOADING),ne(Gr,"title",u().reload),ne(Gr,"aria-label",u().reload),ne(Yr,"aria-label",u().verify),en(Ta,u().verify),ne(Jn,"aria-label",u().cancel),en(Wr,u().cancel)}),De("submit",It,P,!0),ma("keydown",pe,re),uc(pe,()=>i(b),C=>A(b,C)),De("click",Gr,()=>{var C;return(C=s())==null?void 0:C()},!0),De("click",Jn,()=>{var C;return(C=l())==null?void 0:C()},!0),Y(e,Ue),dn(B)}ba(["keydown"]),In(vs,{audioUrl:{},codeChallenge:{},config:{},imageUrl:{},onCancel:{},onReload:{},onSubmit:{},strings:{}},[],[],{mode:"open"});var Ic=new Set(["$$slots","$$events","$$legacy","$$host","anchor","children","display","backdrop","onClickOutside","onClickOutsideDelay","onClose","placement","updateUISignal","variant"]),Pc=Ce('<div class="altcha-popover-backdrop" data-backdrop=""></div>'),Lc=Ce('<div class="altcha-popover-arrow"></div>'),Oc=Ce('<div role="button" class="altcha-popover-close">&times;</div>'),Nc=Ce('<!> <div><!> <!> <div class="altcha-popover-content"><!></div></div>',1);function yi(e,t){fn(t,!0);let n=ke(t,"anchor"),r=ke(t,"children"),a=ke(t,"display",7,"standard"),o=ke(t,"backdrop",7,!1),l=ke(t,"onClickOutside"),s=ke(t,"onClickOutsideDelay",7,600),f=ke(t,"onClose"),u=ke(t,"placement",7,"auto"),h=ke(t,"updateUISignal"),m=ke(t,"variant",7,"neutral"),g=ka(t,Ic),p=G(void 0),b=G(void 0),w=G(!1),V=G(0);dt(()=>{u()!=="auto"&&A(w,u()==="top")}),dt(()=>{h()&&Ze()}),li(()=>{const $=a()==="bottomsheet"||a()==="overlay";return $&&(i(b)&&document.body.append(i(b)),i(p)&&document.body.append(i(p))),Ze(),Bn().then(()=>{A(V,Date.now(),!0)}),()=>{$&&(i(b)&&document.body.removeChild(i(b)),i(p)&&document.body.removeChild(i(p)))}});function M(){var $;($=f())==null||$()}function ee($){var pe,_;const Ve=$.target;!((pe=i(p))!=null&&pe.contains(Ve))&&(!s()||i(V)+s()<Date.now())&&((_=l())==null||_())}function Ae(){Ze()}function W(){Ze()}function Ze(){if(n()&&u()==="auto"&&i(p)){const $=n().getBoundingClientRect(),pe=document.documentElement.clientHeight-($.top+$.height)<i(p).clientHeight;i(w)!==pe&&A(w,pe)}}var re={get anchor(){return n()},set anchor($){n($),ve()},get children(){return r()},set children($){r($),ve()},get display(){return a()},set display($="standard"){a($),ve()},get backdrop(){return o()},set backdrop($=!1){o($),ve()},get onClickOutside(){return l()},set onClickOutside($){l($),ve()},get onClickOutsideDelay(){return s()},set onClickOutsideDelay($=600){s($),ve()},get onClose(){return f()},set onClose($){f($),ve()},get placement(){return u()},set placement($="auto"){u($),ve()},get updateUISignal(){return h()},set updateUISignal($){h($),ve()},get variant(){return m()},set variant($="neutral"){m($),ve()}},P=Nc();De("click",Hn,ee,!0),De("resize",Hn,Ae),De("scroll",Hn,W);var be=ar(P);{var Je=$=>{var Ve=Pc();Rn(Ve,pe=>A(b,pe),()=>i(b)),Y($,Ve)};Fe(be,$=>{o()&&$(Je)})}var B=xe(be,2);xa(B,()=>({...g,class:`altcha-popover ${(t.class||"")??""}`,"data-popover":!0,"data-variant":m(),"data-top":i(w),"data-display":a()}));var Ue=He(B);{var It=$=>{var Ve=Lc();Y($,Ve)};Fe(Ue,$=>{a()==="standard"&&$(It)})}var vt=xe(Ue,2);{var Pt=$=>{var Ve=Oc();De("click",Ve,M,!0),Y($,Ve)};Fe(vt,$=>{a()!=="standard"&&$(Pt)})}var Ee=xe(vt,2),yn=He(Ee);return ql(yn,()=>r()??ze),je(Ee),je(B),Rn(B,$=>A(p,$),()=>i(p)),Y(e,P),dn(re)}In(yi,{anchor:{},children:{},display:{},backdrop:{},onClickOutside:{},onClickOutsideDelay:{},onClose:{},placement:{},updateUISignal:{},variant:{}},[],[],{mode:"open"});function jc(e){return Array.from(new Uint8Array(e)).map(t=>t.toString(16).padStart(2,"0")).join("")}function Mc(e,t="altcha-css",n){var r,a;if(typeof document<"u"&&document&&!document.getElementById(t)){const o=document.createElement("style");o.id=t,o.textContent=e;const l=((r=document.currentScript)==null?void 0:r.nonce)??((a=document.querySelector('meta[name="csp-nonce"]'))==null?void 0:a.content);l&&(o.nonce=l),document.head.appendChild(o)}}Object.values(hs);async function ps(e){var g;const{challenge:t,concurrency:n=navigator.hardwareConcurrency,controller:r=new AbortController,createWorker:a,onOutOfMemory:o=p=>p>1?Math.floor(p/2):0,counterMode:l,timeout:s}=e,f=Math.min(16,Math.max(1,n)),u=[],h=()=>{for(const p of u)p.terminate()};for(let p=0;p<f;p++)u.push(await a(t.parameters.algorithm));let m=null;try{m=await Promise.race(u.map((p,b)=>(r.signal.addEventListener("abort",()=>{p.postMessage({type:"abort"})}),new Promise((w,V)=>{p.addEventListener("error",M=>{V(M)}),p.addEventListener("message",M=>{if(M.data){for(const ee of u)ee!==p&&ee.postMessage({type:"abort"});if(M.data.error)return V(new Error(M.data.error))}w(M.data)}),p.postMessage({challenge:t,counterMode:l,counterStart:b,counterStep:f,timeout:s,type:"work"})}))))}catch(p){if(p instanceof Error&&!!((g=p==null?void 0:p.message)!=null&&g.includes("Out of memory"))&&o){h();const w=o(f);if(w)return ps({...e,challenge:t,controller:r,concurrency:w,createWorker:a})}throw p}finally{h()}return r.signal.aborted?null:m||null}class Dc{constructor(t={}){N(this,"TAG_CODES",{INPUT:1,TEXTAREA:2,SELECT:3,BUTTON:4,A:5,DETAILS:6,SUMMARY:7,IFRAME:8,VIDEO:9,AUDIO:10});N(this,"maxSamples");N(this,"sampleInterval");N(this,"target");N(this,"focusStartTime",0);N(this,"focusInteraction",0);N(this,"focusInteractionTimer",null);N(this,"lastPointerSample",0);N(this,"lastTouchSample",0);N(this,"lastScrollSample",0);N(this,"pendingPointer",null);N(this,"pendingTouch",null);N(this,"focus",[]);N(this,"pointer",[]);N(this,"scroll",[]);N(this,"touch",[]);N(this,"onFocus",t=>{if(this.focusInteraction===2)return;const n=t.target;if(!(n instanceof Element))return;const r=performance.now();this.focusStartTime===0&&(this.focusStartTime=r),this.focus.push([Math.round(r-this.focusStartTime),n.tabIndex,this.TAG_CODES[n.tagName]??0,this.focusInteraction?1:0]),this.evict(this.focus)});N(this,"onInteraction",t=>{this.focusInteraction="keyCode"in t?1:2,this.focusInteractionTimer&&clearTimeout(this.focusInteractionTimer),this.focusInteractionTimer=setTimeout(()=>{this.focusInteraction=0},100)});N(this,"onPointer",t=>{if(t.pointerType==="touch")return;const n=t.timeStamp||performance.now();this.pendingPointer=[Math.round(t.clientX),Math.round(t.clientY),Math.round(n)],n-this.lastPointerSample>=this.sampleInterval&&(this.pointer.push(this.pendingPointer),this.lastPointerSample=n,this.pendingPointer=null,this.evict(this.pointer))});N(this,"onScroll",()=>{const t=performance.now();t-this.lastScrollSample<this.sampleInterval||(this.scroll.push([Math.round(window.scrollY),Math.round(t)]),this.lastScrollSample=t,this.evict(this.scroll))});N(this,"onTouchMove",t=>{const n=t.timeStamp||performance.now(),r=t.touches[0];r&&(this.pendingTouch=[Math.round(r.clientX),Math.round(r.clientY),Math.round(n),Math.round(r.force*1e3)/1e3,Math.round(r.radiusX||0),Math.round(r.radiusY||0)],n-this.lastTouchSample>=this.sampleInterval&&(this.touch.push(this.pendingTouch),this.lastTouchSample=n,this.pendingTouch=null,this.evict(this.touch)))});const{maxSamples:n=60,sampleInterval:r=50,target:a=window}=t;this.maxSamples=n,this.sampleInterval=r,this.target=a,this.attach()}destroy(){const t={capture:!0};this.target.removeEventListener("focusin",this.onFocus,t),this.target.removeEventListener("keydown",this.onInteraction,t),this.target.removeEventListener("pointerdown",this.onInteraction,t),this.target.removeEventListener("pointermove",this.onPointer,t),this.target.removeEventListener("scroll",this.onScroll,t),this.target.removeEventListener("touchmove",this.onTouchMove,t)}export(){return{focus:this.focus,maxTouchPoints:navigator.maxTouchPoints||0,pointer:this.pointer,scroll:this.scroll,time:Date.now(),touch:this.touch}}attach(){const t={passive:!0,capture:!0};this.target.addEventListener("focusin",this.onFocus,t),this.target.addEventListener("keydown",this.onInteraction,t),this.target.addEventListener("pointerdown",this.onInteraction,t),this.target.addEventListener("pointermove",this.onPointer,t),this.target.addEventListener("scroll",this.onScroll,t),this.target.addEventListener("touchmove",this.onTouchMove,t)}evict(t){t.length>this.maxSamples&&t.splice(0,t.length-this.maxSamples)}}var Fc=Ce('<div class="altcha-overlay-backdrop" data-backdrop=""></div>'),Uc=Ce('<div class="altcha-overlay-content"></div>'),Hc=Ce('<div role="button" class="altcha-overlay-close">&times;</div> <!>',1),Vc=Ce('<div class="altcha-floating-arrow"></div>'),zc=Ce('<input type="hidden"/>'),Bc=Ce('<div class="altcha-error">Secure context (HTTPS) required.</div>'),gs=Ce('<div class="altcha-error"> </div>'),Kc=Ce("<!> <!>",1),qc=Ce('<!> <div class="altcha"><!> <div class="altcha-main"><div><div class="altcha-checkbox-wrap"><!> <label><!></label></div> <!></div> <!> <!> <!></div> <!></div>',1);function Gc(e,t){fn(t,!0);const n=()=>lo(h,"$altchaDefaults",a),r=()=>lo(b,"$altchaI18nStore",a),[a,o]=fl(),l='input[type="text"]:not([data-no-spamfilter]), textarea:not([data-no-spamfilter])',s='input[type="submit"], button[type="submit"], button:not([type="button"]):not([type="reset"])',f=["ar","fa","he","ur"],{isSecureContext:u}=globalThis,{store:h}=globalThis.$altcha.defaults,m=navigator.hardwareConcurrency||2,g=navigator.deviceMemory||0,p=g&&g<=4?Math.min(4,m):m,b=globalThis.$altcha.i18n.store,w=t.$$host,V=(c,v)=>{Bn().then(()=>{w==null||w.dispatchEvent(new CustomEvent(c,{detail:v}))})};let M=null,ee=G(hn(new URL(location.origin))),Ae=G(!1),W=G(null),Ze=G(null),re=G(null),P=G(hn(oe.UNVERIFIED)),be=G(void 0),Je=G(void 0),B=G(null),Ue=G(void 0),It=G(null),vt=G(null),Pt=G(null),Ee=G(null),yn=G(hn([])),$=G(0),Ve=G(hn({})),pe=G(!0);const _=nt(()=>({fetch:(c,v)=>fetch(c,v),audioChallengeLanguage:"",auto:"off",barPlacement:"bottom",challenge:"",codeChallenge:null,codeChallengeDisplay:"standard",credentials:null,debug:!1,disableAutoFocus:!1,display:"standard",floatingAnchor:"",floatingOffset:8,floatingPersist:!1,floatingPlacement:"auto",hideFooter:!1,hideLogo:!1,humanInteractionSignature:!0,language:"",mockError:!1,minDuration:500,overlayContent:"",name:"altcha",popoverPlacement:"auto",retryOnOutOfMemoryError:!0,setCookie:null,serverVerificationFields:!1,serverVerificationTimeZone:!1,test:!1,timeout:9e4,type:"checkbox",validationMessage:"",verifyFunction:null,verifyUrl:"",workers:p,...n(),...i(Ve)})),qr=nt(()=>`altcha-checkbox-${t.id||Math.floor(Math.random()*1e12).toString(16)}`),Gr=nt(()=>Zc(i(_).type)),rn=nt(()=>i(_).auto),Yr=nt(()=>i(P)===oe.VERIFYING),Ta=nt(()=>!i(_).hideFooter),Jn=nt(()=>!i(_).hideLogo&&i(_).display!=="bar"),Wr=nt(()=>Jc(r(),[i(_).language,document.documentElement.lang,...navigator.languages])),Zr=nt(()=>f.includes(i(Wr).language)?"rtl":void 0),pt=nt(()=>({...i(Wr).strings})),C=nt(()=>{var c,v,x;return(v=(c=i(W))==null?void 0:c.audio)!=null&&v.match(/^(https?:)?\//)?$a(i(W).audio,i(ee),{language:i(_).audioChallengeLanguage||i(Wr).language}).toString():(x=i(W))==null?void 0:x.audio}),se=nt(()=>{var c,v,x;return(v=(c=i(W))==null?void 0:c.image)!=null&&v.match(/^(https?:)?\//)?$a(i(W).image,i(ee)):(x=i(W))==null?void 0:x.image});dt(()=>{Xr({auto:t.auto,challenge:t.challenge,display:t.display,language:t.language,name:t.name,type:t.type,workers:t.workers})}),dt(()=>{t.theme?w==null||w.setAttribute("theme",t.theme):w==null||w.removeAttribute("theme")}),dt(()=>{if(t.configuration)try{Xr(JSON.parse(t.configuration))}catch{ge("unable to parse the `configuration` attribute (JSON expected)")}}),dt(()=>{i(re)!==i(_).display&&Ra(i(_).display)}),dt(()=>{i(Ae)&&i(P)===oe.VERIFYING&&A(Ae,!1)}),dt(()=>{!i(Ae)&&i(P)===oe.VERIFIED&&A(Ae,!0)}),dt(()=>{if(!i(Ae)){const c=Ai();c&&c.checked&&(c.checked=!1)}}),dt(()=>{var c;i(P)===oe.VERIFIED&&((c=Ai())==null||c.setCustomValidity(""))}),dt(()=>{if(i(rn)==="onload"){const c=setTimeout(()=>{br()},10);return()=>{c&&clearTimeout(c)}}}),dt(()=>{i(vt)&&ge("error:",i(vt))}),dt(()=>{i(Ee)&&i(_).setCookie&&du(i(Ee),i(_).setCookie)}),li(()=>{var c,v;return ge("mounted","3.5.0"),w&&globalThis.$altcha.instances.add(w),A(B,Qc(),!0),(c=i(B))==null||c.addEventListener("reset",Cs),(v=i(B))==null||v.addEventListener("submit",As,{capture:!0}),document.addEventListener("focusin",Ss),Xn(),i(_).humanInteractionSignature&&(ge("human interaction signature enabled"),M=new Dc),V("load"),u||ge("secure context (HTTPS) required"),()=>{var x,y;Ei(),w&&globalThis.$altcha.instances.delete(w),i(Pt)&&clearTimeout(i(Pt)),(x=i(B))==null||x.removeEventListener("reset",Cs),(y=i(B))==null||y.removeEventListener("submit",As,{capture:!0}),document.removeEventListener("focusin",Ss),M==null||M.destroy()}});function Xn(){A(yn,[...globalThis.$altcha.plugins].map(c=>new c(w)),!0),ge("activating plugins",i(yn).map(c=>c.constructor.name));for(const c of i(yn))c.activate()}async function Jr(c,...v){let x;for(const y of i(yn))x=await y[c].call(y,...v);return x}function Ei(){for(const c of i(yn))c.destroy()}function Si(c){const[v,x]=c.salt.split("?"),y={};if(x)try{Object.assign(y,Object.fromEntries(new URLSearchParams(x).entries()))}catch{}const F={codeChallenge:c.codeChallenge,parameters:{algorithm:c.algorithm,cost:1,data:y,expiresAt:y!=null&&y.expires?parseInt(y.expires,10):void 0,keyLength:c.algorithm==="SHA-512"?64:c.algorithm==="SHA-384"?48:32,nonce:jc(new TextEncoder().encode(c.salt)),keyPrefix:c.challenge,salt:""},signature:c.signature};return Object.defineProperties(F,{_originalSalt:{enumerable:!1,value:c.salt,writable:!1},_version:{enumerable:!1,value:1,writable:!1}}),F}function Ci(c,v){return{algorithm:c.parameters.algorithm,challenge:c.parameters.keyPrefix,number:v.counter,salt:"_originalSalt"in c?c._originalSalt:c.parameters.nonce,signature:c.signature,took:v.time||0}}async function it(c){await new Promise(v=>setTimeout(v,c))}async function an(c=i(_).challenge,v){const x=await Jr("onFetchChallenge",c);let y=null;if(x!==void 0)return x;if(typeof c=="string")if(c.startsWith("{")){ge("parsing JSON challenge");try{y=JSON.parse(c)}catch{throw new Error("Unable to parse JSON challenge.")}}else{ge("fetching challenge from",(v==null?void 0:v.method)||"GET",c),A(ee,new URL(c,location.origin),!0);const F=await i(_).fetch(c,{credentials:i(_).credentials||void 0,...v});await $s(F);const O=F.headers.get("x-altcha-config");O&&cu(O);const ce=await F.json();if(ce&&"his"in ce&&ce.his){if(ge("requested HIS"),!M)throw new Error("Server requested HIS data but collector is disabled.");return an($a(ce.his.url,i(ee)),{body:JSON.stringify({his:M.export()}),headers:{"content-type":"application/json"},method:"POST"})}ce&&"hisResult"in ce&&ce.hisResult&&ge("HIS result",ce.hisResult),y=ce}else if(c&&typeof c=="object")try{y=JSON.parse(JSON.stringify(c))}catch{throw new Error("Unable to parse JSON challenge.")}if(Yc(y)&&(y=Si(y)),!Wc(y))throw new Error("Challenge validation failed.");return y}function Yc(c){return c!==null&&typeof c=="object"&&"challenge"in c}function Wc(c){return!!c&&typeof c=="object"&&"parameters"in c&&!!c.parameters&&typeof c.parameters=="object"&&"algorithm"in c.parameters&&"nonce"in c.parameters&&"salt"in c.parameters&&"keyPrefix"in c.parameters}function Ai(){return document.getElementById(i(qr))}function Zc(c){switch(c){case"checkbox":return us;case"switch":return ds;case"native":default:return fs}}function Jc(c,v){const x=Object.keys(c).map(F=>F.toLowerCase());let y=v.reduce((F,O)=>(O=O.toLowerCase(),F||(c[O]?O:null)||x.find(ce=>O.split("-")[0]===ce.split("-")[0])||null),null);return c[y||""]||(y="en"),{language:y,strings:c[y]}}function Xc(c){switch(c){case"bar":return i(_).barPlacement||"bottom";case"floating":return i(_).floatingPlacement||"auto";default:return}}function Qc(){var c,v;if(t.form){const x=w==null?void 0:w.getRootNode(),y=(c=x==null?void 0:x.getElementById)==null?void 0:c.call(x,t.form);return y instanceof HTMLFormElement?y:null}return((v=i(Ue))==null?void 0:v.closest("form"))??null}function Es(c){return i(B)?Array.from(i(B).elements).filter(v=>v.matches(c)):[]}function eu(c){return Es(l).reduce((x,y)=>{const F=y.name,O=y.value;return F&&O&&(x[F]=/\n/.test(O)?O.replace(new RegExp("(?<!\\r)\\n","g"),`\r
`):O),x},{})}function tu(){try{return Intl.DateTimeFormat().resolvedOptions().timeZone}catch{}}function $a(c,v,x){const y=new URL(c,v);if(y.search||(y.search=v.search),x)for(const F in x)x[F]!==void 0&&x[F]!==null&&y.searchParams.set(F,x[F]);return y.toString()}function nu(c){!i(Ae)&&c.currentTarget.checked?(c.preventDefault(),c.currentTarget.checked=!1,i(P)!==oe.VERIFYING&&br()):c.currentTarget.checked||(c.preventDefault(),Lt())}function ru(c){i(P)===oe.VERIFYING?c.currentTarget.setCustomValidity(i(pt).waitAlert):i(_).validationMessage&&c.currentTarget.setCustomValidity(i(_).validationMessage)}function au(){Ra(i(_).display),Lt()}function iu(){Ia()}function ou(c){const v=c.target;i(_).display==="floating"&&v&&!(w!=null&&w.contains(v))&&!v.hasAttribute("data-backdrop")&&!v.closest("[data-popover]")&&i(P)!==oe.VERIFIED&&!i(_).floatingPersist&&Ti()}function Ss(c){const v=c.target;i(rn)==="onfocus"&&i(P)===oe.UNVERIFIED&&i(B)&&v instanceof Element&&(i(B).contains(v)||v.form===i(B))&&br()}function Cs(){Ra(i(_).display),Lt()}function As(c){const v=c.target;(v==null?void 0:v.getAttribute("data-code-challenge"))!=="true"&&i(rn)==="onsubmit"&&i(P)===oe.UNVERIFIED&&(c.preventDefault(),c.stopPropagation(),A(It,c.submitter,!0),$i(),br().then(x=>{x&&!i(W)&&Bn().then(()=>{Ts(i(It))})}))}function su(c){c.persisted&&(Ra(i(_).display),Lt())}function lu(){Ia()}function cu(c){var v,x;try{const y=JSON.parse(c);y&&typeof y=="object"&&Xr({serverVerificationFields:(v=y==null?void 0:y.sentinel)==null?void 0:v.fields,serverVerificationTimeZone:(x=y==null?void 0:y.sentinel)==null?void 0:x.timeZone,verifyUrl:y.verifyurl,...y})}catch(y){ge("unable to configure from x-altcha-config header",y)}}function uu(c=20){if(!i(Ue))return;const v=i(_).floatingPlacement;if(!i(Je)&&(A(Je,(i(_).floatingAnchor instanceof HTMLElement?i(_).floatingAnchor:i(_).floatingAnchor?document.querySelector(i(_).floatingAnchor):Es(s)[0])||i(B),!0),!i(Je))){ge("unable to find floating anchor element");return}const x=parseInt(i(_).floatingOffset,10)||12,y=i(Je).getBoundingClientRect(),F=i(Ue).getBoundingClientRect(),O=document.documentElement.clientHeight,ce=document.documentElement.clientWidth,Xe=!v||v==="auto"?y.bottom+F.height+x+c>O:v==="top",we=Math.max(c,Math.min(ce-c-F.width,y.left+y.width/2-F.width/2));if(i(Ue).style.setProperty("--altcha-floating-left",`${we}px`),i(Ue).style.setProperty("--altcha-floating-top",Xe?`${y.top-(F.height+x)}px`:`${y.bottom+x}px`),i(Ue).setAttribute("data-floating-position",Xe?"top":"bottom"),i(be)){const ot=i(be).getBoundingClientRect();i(be).style.left=y.left-we+y.width/2-ot.width/2+"px"}}async function fu(c,v){const x=await Jr("onRequestServerVerification",c,v);if(x!==void 0)return x;if(ge("requesting server verification from",i(_).verifyUrl),!i(_).verifyUrl)throw new Error("Parameter verifyUrl must be set for server verification.");const y=await i(_).fetch($a(i(_).verifyUrl,i(ee)),{body:JSON.stringify({code:v,fields:i(_).serverVerificationFields?eu():void 0,payload:c,timeZone:i(_).serverVerificationTimeZone?tu():void 0}),credentials:i(_).credentials||void 0,headers:{"Content-Type":"application/json"},method:"POST"});await $s(y);const F=await y.json();return F&&typeof F=="object"&&"payload"in F&&F.payload&&V("serververification",F),F}function Ts(c){var v;i(B)&&"requestSubmit"in i(B)?i(B).requestSubmit(c):(v=i(B))!=null&&v.reportValidity()&&(c?c.click():i(B).submit())}function du(c,v={}){const{domain:x,name:y=i(_).name,maxAge:F,path:O,sameSite:ce,secure:Xe}=v;let we=`${encodeURIComponent(y)}=${encodeURIComponent(c)}`;x&&(we+=`; Domain=${x}`),F!=null&&(we+=`; Max-Age=${F}`),O&&(we+=`; Path=${O}`),ce&&(we+=`; SameSite=${ce}`),Xe&&(we+="; Secure"),document.cookie=we}function Ra(c){switch(c){case"bar":case"floating":case"overlay":Ti(),(!i(rn)||i(rn)==="off")&&(i(Ve).auto="onsubmit");break;case"standard":$i()}i(re)!==c&&A(re,c,!0)}function hu(c){i(Pt)&&clearTimeout(i(Pt));const v=()=>{i(P)!==oe.UNVERIFIED?(A(Ae,!1),Ot(oe.EXPIRED)):Lt(),V("expired")},x=c*1e3-Date.now();x>=1?A(Pt,setTimeout(v,x),!0):v()}async function $s(c){var x;if(c.status>=400){if((x=c.headers.get("content-type"))!=null&&x.includes("/json")){let y;try{y=await c.json()}catch{}if(y&&"error"in y)throw new Error(`Server responded with ${c.status} - ${y.error}`)}throw new Error(`Server responded with ${c.status}.`)}const v=c.headers.get("content-type");if(!v||!v.includes("/json"))throw new Error(`Server responded with invalid content-type. Expected application/json, received ${v}.`)}async function Rs(c){var x;if(!i(Ee)){Ot(oe.ERROR,"Cannot verify code challenge without PoW payload.");return}Ot(oe.VERIFYING);let v=null;if(i(_).verifyUrl)v=await fu(i(Ee),c);else if(i(_).verifyFunction)v=await i(_).verifyFunction(i(Ee),c);else{Ot(oe.ERROR,"Parameter verifyUrl is required for code challenge verification.");return}v!=null&&v.payload&&(A(Ee,v.payload,!0),ge("server payload",i(Ee))),(v==null?void 0:v.verified)===!0?(ge("verified"),Ot(oe.VERIFIED),V("verified",{payload:i(Ee)}),i(rn)==="onsubmit"&&Bn().then(()=>{Ts(i(It))})):Ot(oe.ERROR,(v==null?void 0:v.reason)||"Verification failed."),i(_).disableAutoFocus||(x=Ai())==null||x.focus()}function Xr(c){Object.assign(i(Ve),{...Object.fromEntries(Object.entries(c).filter(([v,x])=>x!==void 0))})}function vu(){return{...i(_)}}function pu(){return i(P)}function Ti(){A(pe,!1)}function ge(...c){(i(_).debug||c.some(v=>v instanceof Error))&&console[c[0]instanceof Error?"error":"log"]("ALTCHA",`[name=${i(_).name}]`,...c)}function Lt(c=oe.UNVERIFIED,v=null){A(Ae,!1),A(vt,v,!0),A(Ee,null),i(Ze)&&i(Ze).abort(),i(Pt)&&(clearTimeout(i(Pt)),A(Pt,null)),Ot(c)}function Ot(c,v=null){A(P,c,!0),A(vt,v,!0),V("statechange",{payload:i(Ee),state:i(P)})}function $i(){A(pe,!0),Bn().then(()=>{Ia()})}function Ia(){switch(i(_).display){case"floating":return uu()}A($,i($)+1)}async function br(c={}){var ot,On;const{concurrency:v=Math.max(1,i(_).workers),controller:x=new AbortController,minDuration:y=i(_).minDuration}=c,F=performance.now();let O=null,ce=null,Xe=!1;const we=await Jr("onVerify",c);if(we!==void 0)return we;Lt(oe.VERIFYING),A(Ze,x,!0);try{if(!u)throw new Error("Secure context (HTTPS) required.");if(i(_).mockError)throw new Error("Mock error.");if(i(_).test)return ge("running test mode with null challenge"),await it(Math.max(0,y-(performance.now()-F))),(ot=i(Ze))!=null&&ot.signal.aborted?(Lt(),null):(A(Ee,btoa(JSON.stringify({challenge:null,solution:null,test:!0})),!0),ge("verified"),Ot(oe.VERIFIED),V("verified",{payload:i(Ee)}),{payload:i(Ee)});if(O=await an(),!O)throw new Error("Failed to fetch challenge.");ge("challenge",O),"configuration"in O&&(ge("re-configuring from challenge",O.configuration),Xr(O.configuration)),O.parameters.expiresAt&&hu(O.parameters.expiresAt),Xe="_version"in O&&O._version===1;const zt=globalThis.$altcha.algorithms.get(O.parameters.algorithm);if(!zt)throw new Error(`Unsupported algorithm ${O.parameters.algorithm}.`);if(ce=await ps({challenge:O,concurrency:v,controller:x,createWorker:zt,counterMode:Xe?"string":"uint32",onOutOfMemory:Ms=>{if(ge("out of memory error received"),V("outofmemory"),i(_).retryOnOutOfMemoryError&&Ms>1){const Ds=Math.floor(Ms/2);return ge(`retrying with ${Ds} workers...`),Ds}},timeout:i(_).timeout}),(On=i(Ze))!=null&&On.signal.aborted)return Lt(),null;if(!ce)throw new Error("Failed to find solution.");ge("solution",ce),await it(Math.max(0,y-(performance.now()-F))),A(W,O.codeChallenge||i(_).codeChallenge||null,!0),Xe?A(Ee,btoa(JSON.stringify(Ci(O,ce))),!0):A(Ee,btoa(JSON.stringify({challenge:{parameters:O.parameters,signature:O.signature},solution:ce})),!0),i(W)?(ge("requesting code verification"),Ot(oe.CODE),V("codechallenge",{codeChallenge:i(W)})):i(_).verifyUrl?await Rs():(ge("verified"),Ot(oe.VERIFIED),V("verified",{payload:i(Ee)}))}catch(zt){return ge("verification failed",zt),Ot(oe.ERROR,String(zt)),null}finally{A(Ze,null)}return{challenge:O,payload:i(Ee),solution:ce}}var gu={configure:Xr,getConfiguration:vu,getState:pu,hide:Ti,log:ge,reset:Lt,setState:Ot,show:$i,updateUI:Ia,verify:br},Is=qc();De("scroll",Ua,iu),De("click",Ua,ou),De("pageshow",Hn,su),De("resize",Hn,lu);var Ps=ar(Is);{var mu=c=>{var v=Fc();Y(c,v)};Fe(Ps,c=>{i(_).display==="overlay"&&i(pe)&&c(mu)})}var on=xe(Ps,2),Ls=He(on);{var bu=c=>{var v=Hc(),x=ar(v),y=xe(x,2);{var F=O=>{var ce=Uc();Zo(ce,()=>{var Xe;return(Xe=document.querySelector(i(_).overlayContent))==null?void 0:Xe.innerHTML},!0),je(ce),Y(O,ce)};Fe(y,O=>{i(_).overlayContent&&O(F)})}De("click",x,au,!0),Y(c,v)};Fe(Ls,c=>{i(_).display==="overlay"&&i(pe)&&c(bu)})}var Ri=xe(Ls,2),Ii=He(Ri),Pi=He(Ii),Os=He(Pi);{let c=nt(()=>i(_).display==="standard"&&i(rn)!=="onsubmit"||i(P)===oe.VERIFYING);Wl(Os,()=>i(Gr),(v,x)=>{x(v,{get id(){return i(qr)},get form(){return t.form},name:"",get required(){return i(c)},get loading(){return i(Yr)},get checked(){return i(Ae)},onchange:nu,oninvalid:ru})})}var Li=xe(Os,2),wu=He(Li);{var yu=c=>{var v=wa();We(()=>en(v,i(pt).verificationRequired)),Y(c,v)},_u=c=>{var v=wa();We(()=>en(v,i(pt).verifying)),Y(c,v)},xu=c=>{var v=wa();We(()=>en(v,i(pt).verified)),Y(c,v)},ku=c=>{var v=wa();We(()=>en(v,i(pt).label)),Y(c,v)};Fe(wu,c=>{i(P)===oe.CODE&&i(W)?c(yu):i(P)===oe.VERIFYING?c(_u,1):i(P)===oe.VERIFIED?c(xu,2):c(ku,-1)})}je(Li),je(Pi);var Eu=xe(Pi,2);{var Su=c=>{bi(c,{get strings(){return i(pt)}})};Fe(Eu,c=>{i(Jn)&&c(Su)})}je(Ii);var Ns=xe(Ii,2);{var Cu=c=>{{let v=nt(()=>i(_).display==="bar"&&i(Jn));wi(c,{get logo(){return i(v)},get strings(){return i(pt)}})}};Fe(Ns,c=>{i(Ta)&&c(Cu)})}var js=xe(Ns,2);{var Au=c=>{var v=Vc();Rn(v,x=>A(be,x),()=>i(be)),Y(c,v)};Fe(js,c=>{i(_).display==="floating"&&c(Au)})}var Tu=xe(js,2);{var $u=c=>{var v=zc();hi(v),We(()=>{ne(v,"form",t.form),ne(v,"name",i(_).name),lc(v,i(Ee))}),Y(c,v)};Fe(Tu,c=>{i(_).setCookie||c($u)})}je(Ri);var Ru=xe(Ri,2);{var Iu=c=>{yi(c,{get anchor(){return i(Ue)},onClickOutside:()=>{u&&Lt()},get placement(){return i(_).popoverPlacement},role:"alert",variant:"error",get dir(){return i(Zr)},get updateUISignal(){return i($)},children:(v,x)=>{var y=Go(),F=ar(y);{var O=we=>{var ot=Bc();Y(we,ot)},ce=we=>{var ot=gs(),On=ir(ot,!0);We(()=>en(On,i(pt).expired)),Y(we,ot)},Xe=we=>{var ot=gs(),On=ir(ot,!0);We(()=>{ne(ot,"title",i(vt)),en(On,i(pt).error)}),Y(we,ot)};Fe(F,we=>{!i(vt)&&!u?we(O):!i(vt)&&i(P)===oe.EXPIRED?we(ce,1):we(Xe,-1)})}Y(v,y)},$$slots:{default:!0}})},Pu=c=>{var v=Go(),x=ar(v);Yl(x,()=>i(W),y=>{{let F=nt(()=>i(_).codeChallengeDisplay!=="standard");yi(y,{get anchor(){return i(Ue)},get backdrop(){return i(F)},get display(){return i(_).codeChallengeDisplay},onClose:()=>{Lt()},get placement(){return i(_).popoverPlacement},role:"dialog",get"aria-label"(){return i(pt).verificationRequired},get dir(){return i(Zr)},get updateUISignal(){return i($)},children:(O,ce)=>{var Xe=Kc(),we=ar(Xe);vs(we,{get audioUrl(){return i(C)},get imageUrl(){return i(se)},onCancel:()=>Lt(),onReload:()=>br(),onSubmit:zt=>Rs(zt),get codeChallenge(){return i(W)},get config(){return i(_)},get strings(){return i(pt)}});var ot=xe(we,2);{var On=zt=>{wi(zt,{get logo(){return i(Jn)},get strings(){return i(pt)}})};Fe(ot,zt=>{i(Ta)&&i(_).codeChallengeDisplay!=="standard"&&zt(On)})}Y(O,Xe)},$$slots:{default:!0}})}}),Y(c,v)};Fe(Ru,c=>{i(vt)||i(P)===oe.EXPIRED||!u?c(Iu):i(W)&&i(P)===oe.CODE&&c(Pu,1)})}je(on),Rn(on,c=>A(Ue,c),()=>i(Ue)),We(c=>{ne(on,"data-state",i(P)),ne(on,"data-display",i(_).display||void 0),ne(on,"data-placement",c),ne(on,"data-visible",i(pe)||void 0),ne(on,"dir",i(Zr)),ne(Li,"for",i(qr)),on.dir=on.dir},[()=>Xc(i(_).display)]),Y(e,Is);var Lu=dn(gu);return o(),Lu}typeof window<"u"&&window.customElements&&!customElements.get("altcha-widget")&&customElements.define("altcha-widget",In(Gc,{auto:{type:"String"},challenge:{type:"String"},configuration:{type:"String"},display:{type:"String"},form:{type:"String"},language:{type:"String"},name:{type:"String"},theme:{type:"String"},type:{type:"String"},workers:{type:"Number"}},[],["configure","getConfiguration","getState","hide","log","reset","setState","show","updateUI","verify"]));const ms=`(function() {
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
}`),$altcha.algorithms.set("SHA-256",()=>new xi),$altcha.algorithms.set("SHA-384",()=>new xi),$altcha.algorithms.set("SHA-512",()=>new xi),$altcha.algorithms.set("PBKDF2/SHA-256",()=>new _i),$altcha.algorithms.set("PBKDF2/SHA-384",()=>new _i),$altcha.algorithms.set("PBKDF2/SHA-512",()=>new _i),zs}nf();const Oa=()=>{};function rf(S,E){return S!=S?E==E:S!==E||S!==null&&typeof S=="object"||typeof S=="function"}function af(S,E,I){if(S==null)return E(void 0),Oa;const J=sf(()=>S.subscribe(E,I));return J.unsubscribe?()=>J.unsubscribe():J}const wr=[];function of(S,E=Oa){let I=null;const J=new Set;function Le(ye){if(rf(S,ye)&&(S=ye,I)){const le=!wr.length;for(const ae of J)ae[1](),wr.push(ae,S);if(le){for(let ae=0;ae<wr.length;ae+=2)wr[ae][0](wr[ae+1]);wr.length=0}}}function Me(ye){Le(ye(S))}function T(ye,le=Oa){const ae=[ye,le];return J.add(ae),J.size===1&&(I=E(Le,Me)||Oa),ye(S),()=>{J.delete(ae),J.size===0&&I&&(I(),I=null)}}return{set:Le,update:Me,subscribe:T}}function Pa(S){let E;return af(S,I=>E=I)(),E}let Mi=!1;function sf(S){var E=Mi;try{return Mi=!0,S()}finally{Mi=E}}function Ks(S){const E={get:I=>Pa(E.store)[I],set:(I,J)=>{typeof I=="string"?Object.assign(Pa(E.store),{[I]:J}):Object.assign(Pa(E.store),I),E.store.set(Pa(E.store))},store:of(S)};return E}globalThis.$altcha=globalThis.$altcha||{algorithms:new Map,defaults:Ks({}),i18n:Ks({}),instances:new Set,plugins:new Set};const lf={ariaLinkLabel:"Altcha (官方网站)",enterCode:"输入代码",enterCodeAria:"输入您听到的代码。按空格键播放音频。",error:"验证失败。稍后再试。",expired:"验证已过期。请重试。",footer:'由 <a href="https://altcha.org/" target="_blank" rel="noopener" aria-label="Altcha (官方网站，在新标签页中打开)">ALTCHA</a> 保护',getAudioChallenge:"获取音频挑战",label:"我不是机器人",loading:"加载中...",reload:"重新加载",verify:"验证",verificationRequired:"需要验证！",verified:"已验证",verifying:"正在验证...",waitAlert:"正在验证... 请稍等。",cancel:"取消",enterCodeFromImage:"为继续操作，请输入下图中显示的验证码。"};globalThis.$altcha.i18n.set("zh-cn",lf);let ea=null;const Di=new WeakMap;function cf(){return window.turnstile?Promise.resolve(window.turnstile):ea||(ea=new Promise((S,E)=>{const I=document.createElement("script"),J=()=>{clearTimeout(Le),I.remove(),ea=null,E(new Error("Turnstile 服务无法加载，请稍后重试"))},Le=window.setTimeout(J,15e3);I.src="https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit",I.async=!0,I.addEventListener("error",J,{once:!0}),I.addEventListener("load",()=>{clearTimeout(Le),window.turnstile?S(window.turnstile):J()},{once:!0}),document.head.append(I)}),ea)}async function uf(S,E,I,J,Le){var T;const Me=await cf();if(J.aborted)throw new DOMException("已取消","AbortError");return(T=Di.get(S))==null||T(),new Promise((ye,le)=>{let ae=!1,gt;const he=(Ge,X)=>{clearTimeout(ze),!ae&&(ae=!0,Ge?ye(Ge):le(X??new Error("Turnstile 未完成，请重新验证")))},Qe=()=>{gt&&Me.remove(gt),Di.delete(S),J.removeEventListener("abort",Qe),he(void 0,new DOMException("已取消","AbortError"))},ze=window.setTimeout(()=>{gt&&Me.remove(gt),he(void 0,new Error("Turnstile 验证超时，请重试"))},12e4);J.addEventListener("abort",Qe,{once:!0}),Di.set(S,Qe);try{gt=Me.render(S,{sitekey:E,action:I,language:"zh-CN",callback:Ge=>he(Ge),"error-callback":()=>{Le(),he()},"expired-callback":()=>{Le(),he(void 0,new Error("Turnstile 验证已过期，请重试"))}})}catch(Ge){J.removeEventListener("abort",Qe),he(void 0,Ge instanceof Error?Ge:new Error("Turnstile 无法显示，请重试"))}})}const ff=Z.forwardRef(function({purpose:E},I){const J=Z.useRef(null),Le=Z.useRef(async()=>{throw new Error("人机验证尚未就绪")}),Me=Z.useRef(()=>{}),[T,ye]=Z.useState(""),[le,ae]=Z.useState("verifying"),[gt,he]=Z.useState(""),[Qe,ze]=Z.useState(0);Z.useImperativeHandle(I,()=>({solve:te=>Le.current(te),reset:()=>Me.current()}),[]),Z.useEffect(()=>{const te=J.current;if(!te)return;const Ie=new AbortController,ue=document.createElement("altcha-widget"),mt=document.createElement("div");ue.setAttribute("display","invisible"),ue.setAttribute("language","zh-cn"),ue.setAttribute("workers","2"),te.append(ue);let _e=null,me=null;const et=async Pe=>{if(Ie.signal.aborted)throw new Error("人机验证已取消");if((me==null?void 0:me.purpose)===Pe&&me.expires>Date.now())return ae("verified"),me.result;if(_e){if(_e.purpose===Pe)return _e.promise;await _e.promise.catch(()=>{})}const Te=(async()=>{var Oe;he(""),ae("verifying");const Q=crypto.randomUUID().replaceAll("-",""),ie=await yr(`/auth/human/challenge?purpose=${encodeURIComponent(Pe)}`,"GET",void 0,{traceId:Q});if(Ie.signal.aborted)throw new Error("人机验证已取消");let $e;if(ie.provider==="turnstile"){ye("turnstile"),ue.remove(),mt.replaceChildren(),te.append(mt);const Se=performance.now(),St=await uf(mt,ie.sitekey??"",Pe,Ie.signal,()=>{me=null,ae("error"),he("Turnstile 验证已失效，请重新验证")});if(await new Promise(lt=>{var ct;const bt=setTimeout(lt,Math.max(0,Number(((ct=ie.parameters.data)==null?void 0:ct.minimumSeconds)??2)*1e3-(performance.now()-Se)));Ie.signal.addEventListener("abort",()=>{clearTimeout(bt),lt()},{once:!0})}),Ie.signal.aborted)throw new Error("人机验证已取消");$e={altcha:btoa(JSON.stringify({challenge:{signature:ie.signature}})),turnstile:St,traceId:Q}}else{ye("altcha"),mt.remove(),ue.isConnected||te.append(ue),ue.reset(),await ue.configure({challenge:ie,display:"invisible",auto:"off",workers:2,language:"zh-cn",minDuration:Number(((Oe=ie.parameters.data)==null?void 0:Oe.minimumSeconds)??2)*1e3,humanInteractionSignature:!1});const Se=await ue.verify({controller:Ie});if(!(Se!=null&&Se.payload)||Ie.signal.aborted)throw new Error("人机验证未完成，请重试");$e={altcha:Se.payload,traceId:Q}}return me={purpose:Pe,result:$e,expires:Number(ie.parameters.expiresAt)*1e3},ae("verified"),$e})();_e={purpose:Pe,promise:Te};try{return await Te}catch(Q){throw Ie.signal.aborted||(ae("error"),he(Ui(Q,{}).message)),Q}finally{(_e==null?void 0:_e.promise)===Te&&(_e=null)}};Le.current=et,Me.current=()=>{me=null,he(""),ae("verifying"),ze(Pe=>Pe+1)};const st=()=>{const Pe=ue.getState();(Pe==="expired"||Pe==="error")&&(me=null,ae("error"),he(Pe==="expired"?"安全校验已过期，请重新验证":"安全校验未完成，请重试"))};return ue.addEventListener("statechange",st),et(E).catch(()=>{}),()=>{Ie.abort(),ue.removeEventListener("statechange",st),ue.remove(),mt.remove()}},[E,Qe]);const Ge=()=>{he(""),ae("verifying"),ze(te=>te+1)},X=T==="turnstile";return k.jsxs("div",{className:"stack","data-tour":"human-verification",children:[!X&&k.jsxs("div",{className:"human-verification-bar","data-state":le,role:"status","aria-live":"polite",children:[le==="verifying"&&k.jsxs(k.Fragment,{children:[k.jsx("span",{className:"human-verification-spinner","aria-hidden":"true"}),k.jsx("span",{className:"human-verification-text",children:"正在完成安全校验…"})]}),le==="verified"&&k.jsxs(k.Fragment,{children:[k.jsx(Us,{tone:"ok"}),k.jsx("span",{className:"human-verification-text",children:"已通过安全校验"})]}),le==="error"&&k.jsxs(k.Fragment,{children:[k.jsx(Us,{tone:"bad"}),k.jsx("span",{className:"human-verification-text",children:gt||"安全校验未完成，请重试"}),k.jsx(sn,{type:"button",size:"sm",variant:"link",className:"shrink-0 whitespace-nowrap px-0",onClick:Ge,children:"重新验证"})]})]}),k.jsx("div",{ref:J,className:X?"human-verification-external":"human-verification-altcha-host","aria-hidden":!X||void 0,"aria-label":X?"人机验证":void 0}),X&&gt&&k.jsxs(Nn,{tone:"bad",children:[gt,k.jsx(sn,{type:"button",size:"sm",variant:"link",className:"ml-1 whitespace-nowrap",onClick:Ge,children:"重新验证"})]})]})}),Fi={login:"欢迎回来",reset:"恢复账户",register:"创建账户"},df={login:"登录 Weir，管理你的节点与订阅。",reset:"通过邮箱验证码设置新密码。原有会话会被撤销。",register:"邀请码可附带初始套餐；其余节点与订阅权限由管理员分配。"},hf={invalid_email:"email",email_taken:"email",email_suffix_denied:"email",email_disposable:"email",email_mx_missing:"email",email_mx_unavailable:"email",email_verification_required:"email",weak_password:"password",invalid_password:"password",invalid_credentials:"password",invalid_verification_code:"code",invalid_email_code:"code",invalid_code:"code",invalid_second_factor:"code",invalid_access_code:"invite_code",access_code_cooldown:"invite_code",second_factor_required:"code"};function _f({done:S}){var En,Sn,Cn,An,Er,Sr,ia,oa,sa,la;const E=Z.useId(),I=Z.useRef(null),[J,Le]=ju(),Me=J.get("auth"),T=Me==="verify"?"register":Me==="reset"||Me==="register"?Me:"login",ye=Mu();Du({page:"登录",tab:Fi[T]});const le=Fu({queryKey:["auth-policy"],queryFn:()=>yr("/public"),retry:!1}),[ae,gt]=Z.useState(""),[he,Qe]=Z.useState(""),[ze,Ge]=Z.useState(""),[X,te]=Z.useState(""),[Ie,ue]=Z.useState(""),[mt,_e]=Z.useState(!1),[me,et]=Z.useState(""),[st,Pe]=Z.useState(!1),[Te,Q]=Z.useState(null),[ie,$e]=Z.useState(""),Oe=Z.useMemo(()=>Uu(Te),[Te]),Se=Z.useMemo(()=>{if(X||T==="login"||!he||Hs(he))return"";const j=Hu(he,ae);return j.weak?Vu(j.reason):""},[X,T,he,ae]),St=j=>Q(Ui(j,hf)),[lt,bt]=Z.useState(0),ct=Z.useRef(null),[Na,Bt]=Z.useState(!1),[Qn,ln]=Z.useState("");zu(X?"验证身份":Fi[T]);const _n=!X&&(T!=="login"||Na||!!((En=le.data)!=null&&En.human_login_required)),xn=j=>{j instanceof Ju&&(j.code==="human_verification_required"||j.code==="human_verification_invalid")&&Bt(!0),St(j)},wt=Z.useRef(null),cn=Z.useRef(S);cn.current=S;const[xr,aa]=Z.useState("");Z.useEffect(()=>{var Ct;if(aa(""),_e(!1),T!=="login"||X||!((Ct=le.data)!=null&&Ct.passkey_enabled))return;const j=new AbortController;return wt.current=j,Xu(j.signal).then(Nt=>{Nt&&!j.signal.aborted&&(Le({},{replace:!0}),cn.current())}).catch(Nt=>{j.signal.aborted||aa(`通行密钥暂不可用：${Ui(Nt,{}).message}仍可使用密码登录。`)}),()=>{j.abort(),wt.current===j&&(wt.current=null)}},[T,X,(Sn=le.data)==null?void 0:Sn.passkey_enabled,Le]),Z.useEffect(()=>{if(!lt)return;const j=window.setTimeout(()=>bt(Ct=>Math.max(0,Ct-1)),1e3);return()=>clearTimeout(j)},[lt]),Z.useEffect(()=>{te(""),ue(""),Qe(""),Ge(""),Q(null),Bt(!1)},[T]);const kr=T==="register"&&!((Cn=le.data)!=null&&Cn.registration_enabled)||T==="reset"&&!((An=le.data)!=null&&An.password_reset),er=!!X||T==="reset"||T==="register"&&((Er=le.data)==null?void 0:Er.email_verification);function kn(j){st||(te(""),ue(""),Q(null),$e(""),Le(j==="login"?{}:{auth:j},{replace:!0}))}function tr(){Qe(""),ue(""),Le({},{replace:!0}),S()}async function jn(){var j,Ct,Nt,jt;if(!kr){(j=wt.current)==null||j.abort(),Pe(!0),Q(null),$e("");try{if(X){await yr("/auth/mfa","POST",{challenge:X,code:Ie}),tr();return}if(T==="login"){const un=_n?await((Ct=ct.current)==null?void 0:Ct.solve("login")):void 0;if(_n&&!un)throw new Error("请等待人机验证就绪");const Cr=await yr("/auth/login","POST",{email:ae,password:he,website:Qn,altcha:un==null?void 0:un.altcha},{traceId:un==null?void 0:un.traceId});Qe(""),Cr.mfa_required&&Cr.challenge?(te(Cr.challenge),ue("")):tr();return}const Tn=T==="reset"?"/auth/reset":"/auth/register",nr=await((Nt=ct.current)==null?void 0:Nt.solve(T));if(!nr)throw new Error("请等待人机验证就绪");await yr(Tn,"POST",{email:ae,password:he,code:Ie,invite_code:T==="register"?me:void 0,website:Qn,altcha:nr.altcha,turnstile:nr.turnstile},{traceId:nr.traceId}),kn("login"),Qe(""),Ge(""),ue(""),Le({},{replace:!0}),$e(T==="reset"?"密码已重设，请使用新密码登录。":"账户创建成功，请登录查看初始套餐与授权。")}catch(Tn){xn(Tn)}finally{(jt=ct.current)==null||jt.reset(),Pe(!1)}}}async function Mn(){var j,Ct,Nt;if(!(!((j=I.current)!=null&&j.reportValidity())||st||lt)){Pe(!0),Q(null),$e("");try{const jt=await((Ct=ct.current)==null?void 0:Ct.solve("email"));if(!jt)throw new Error("请等待人机验证就绪");const Tn=await yr("/auth/email","POST",{email:ae,purpose:T==="reset"?"reset":"register",invite_code:T==="register"?me:void 0,altcha:jt.altcha,turnstile:jt.turnstile,website:Qn},{traceId:jt.traceId});bt(Tn.retry_after??60),$e(`若此邮箱符合条件，验证码将发送到邮箱；请检查收件箱与垃圾邮件。验证码 ${Tn.expires_in??600} 秒有效。`)}catch(jt){St(jt)}finally{(Nt=ct.current)==null||Nt.reset(),Pe(!1)}}}return k.jsxs("main",{className:"auth-screen",children:[k.jsx(Bu,{demo:!0,centerLon:-35}),k.jsxs("div",{className:"auth-container",children:[k.jsx("a",{href:"/",className:"auth-brand","aria-label":`${ye.name} 首页`,children:k.jsx(Ku,{})}),k.jsx("h1",{className:"auth-title",children:X?"验证你的身份":Fi[T]}),k.jsx("p",{className:"auth-subtitle",children:X?"输入身份验证器中的六位验证码，或使用一枚未使用的恢复码。":T==="login"?`登录 ${ye.name}，管理你的节点与订阅。`:df[T]}),k.jsx(qu,{className:"auth-card",size:"lg",children:k.jsxs(Gu,{children:[le.isPending&&k.jsx("p",{className:"auth-hint",role:"status",children:"正在读取登录方式…"}),le.isError&&k.jsxs(Nn,{tone:"bad",children:["登录方式暂时无法读取。",k.jsx(sn,{type:"button",variant:"link",size:"sm",className:"ml-1 h-auto p-0 whitespace-nowrap",onClick:()=>le.refetch(),children:"重新读取"})]}),kr&&!le.isPending?k.jsx("div",{className:"stack",children:k.jsx(Nn,{tone:"warn",role:"status",children:le.isError?"当前账户策略未知，请重新读取后再继续。":T==="register"?"注册暂未开放，请联系管理员创建账户。":"尚未配置邮件服务，无法找回密码。"})}):k.jsxs(Yu,{busy:st,errors:Oe,onSubmit:()=>void jn(),className:"auth-form",children:[k.jsxs("div",{className:"auth-honeypot","aria-hidden":"true",inert:!0,children:[k.jsx("label",{htmlFor:E+"website",children:"网站"}),k.jsx(Ni,{id:E+"website",name:"website",autoComplete:"off",tabIndex:-1,value:Qn,onChange:j=>ln(j.target.value)})]}),!1,!X&&k.jsx(Qr,{label:"邮箱",htmlFor:E+"email",name:"email",children:k.jsx(Ni,{ref:I,id:E+"email",type:"email",autoComplete:T==="login"?"username webauthn":"username",required:!0,value:ae,onChange:j=>gt(j.target.value),placeholder:"you@example.com"})}),!X&&k.jsx(Qr,{label:T==="reset"?"新密码":"密码",htmlFor:E+"password",name:"password",hint:T!=="login"?"至少 6 个字符。":void 0,customError:T!=="login"&&he?Hs(he):"",children:k.jsx(ji,{id:E+"password",autoComplete:T==="login"?"current-password":"new-password",required:!0,value:he,onChange:j=>Qe(j.target.value)})}),Se&&k.jsx(Nn,{tone:"warn",role:"status",children:Se}),!X&&(T==="reset"||T==="register")&&k.jsx(Qr,{label:"确认密码",htmlFor:E+"confirm",customError:ze&&ze!==he?"两次输入的密码不一致":"",children:k.jsx(ji,{id:E+"confirm",autoComplete:"new-password",required:!0,value:ze,onChange:j=>Ge(j.target.value)})}),T==="register"&&((Sr=le.data)==null?void 0:Sr.invite_required)&&k.jsx(Qr,{label:"邀请码",name:"invite_code",hint:"由管理员提供，一码一用；发送验证码前会先校验。",children:k.jsx(ji,{required:!0,minLength:51,maxLength:51,autoComplete:"off",value:me,onChange:j=>et(j.target.value.trim())})}),er&&k.jsxs(Qr,{label:X?mt?"恢复码":"二次验证码":"邮箱验证码",htmlFor:E+"code",name:"code",hint:X?k.jsx(sn,{type:"button",variant:"link",size:"xs",className:"h-auto p-0 whitespace-nowrap",onClick:()=>{_e(j=>!j),ue("")},children:mt?"改用 6 位验证器动态码":"无法打开验证器？改用恢复码"}):void 0,children:[X&&mt?k.jsx(Ni,{id:E+"code",autoComplete:"one-time-code",autoFocus:!0,required:!0,placeholder:"输入 16 位一次性恢复码",value:Ie,onChange:j=>ue(j.target.value.trim())}):k.jsx(Qu,{id:E+"code",length:6,mode:"numeric",groupSize:3,autoFocus:!!X,invalid:!!(Oe!=null&&Oe.code),focusFirstOnInvalid:!0,value:Ie,onValueChange:ue}),!X&&k.jsx("div",{className:"mt-[var(--weir-gap-9)] flex items-center gap-[var(--weir-gap-9)]",children:k.jsx(sn,{type:"button",variant:"outline",className:"whitespace-nowrap",disabled:lt>0,onClick:Mn,children:lt?k.jsxs(k.Fragment,{children:[k.jsx(Wu,{value:lt})," 秒后重新发送"]}):"发送验证码"})})]}),_n&&k.jsx(ff,{ref:ct,purpose:T}),Te&&!Te.field&&k.jsx(Nn,{tone:"bad",children:Te.message}),xr&&T==="login"&&k.jsx(Nn,{tone:"warn",children:xr}),T==="register"&&!!((oa=(ia=le.data)==null?void 0:ia.registration_email_suffixes)!=null&&oa.length)&&k.jsxs(Nn,{children:["允许的邮箱后缀：",le.data.registration_email_suffixes.join("、")]}),ie&&k.jsx(Nn,{tone:"ok",role:"status",children:ie}),k.jsxs(sn,{type:"submit",className:"group w-full justify-center whitespace-nowrap",disabled:le.isPending||!!kr,busy:st,busyText:"正在验证…",children:[X?"验证并登录":T==="login"?"登录":T==="reset"?"重设密码":"创建账户",k.jsx(ef,{size:16,className:"transition-transform duration-[var(--weir-fast)] ease-[var(--weir-ease)] group-hover:translate-x-0.5"})]})]},`${T}:${X?"second-factor":"credentials"}`),k.jsxs("nav",{className:"auth-links","aria-label":"账户操作",children:[X?k.jsxs(sn,{type:"button",variant:"link",disabled:st,onClick:()=>{te(""),ue(""),Q(null)},children:[k.jsx(Vs,{size:14}),"重新登录"]}):T!=="login"?k.jsxs(sn,{type:"button",variant:"link",disabled:st,onClick:()=>kn("login"),children:[k.jsx(Vs,{size:14}),"返回登录"]}):k.jsxs(k.Fragment,{children:[((sa=le.data)==null?void 0:sa.password_reset)&&k.jsx(sn,{type:"button",variant:"link",disabled:st,onClick:()=>kn("reset"),children:"忘记密码"}),((la=le.data)==null?void 0:la.registration_enabled)&&k.jsx(sn,{type:"button",variant:"link",onClick:()=>kn("register"),children:"注册账户"})]}),Zu(ye.support_url)&&k.jsx("a",{href:ye.support_url,target:"_blank",rel:"noopener noreferrer",className:"inline-flex min-h-[var(--weir-tap-sm)] items-center text-meta text-[var(--weir-ink-3)] underline underline-offset-4 hover:text-[var(--weir-ink)] whitespace-nowrap",children:"帮助与支持"})]})]})})]})]})}export{_f as LoginPage};
