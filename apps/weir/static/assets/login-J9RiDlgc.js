var Iu=Object.defineProperty;var Ms=E=>{throw TypeError(E)};var Lu=(E,k,P)=>k in E?Iu(E,k,{enumerable:!0,configurable:!0,writable:!0,value:P}):E[k]=P;var N=(E,k,P)=>Lu(E,typeof k!="symbol"?k+"":k,P),Pi=(E,k,P)=>k.has(E)||Ms("Cannot "+P);var d=(E,k,P)=>(Pi(E,k,"read from private field"),P?P.call(E):k.get(E)),j=(E,k,P)=>k.has(E)?Ms("Cannot add the same private member more than once"):k instanceof WeakSet?k.add(E):k.set(E,P),L=(E,k,P,J)=>(Pi(E,k,"write to private field"),J?J.call(E,P):k.set(E,P),P),K=(E,k,P)=>(Pi(E,k,"access private method"),P);import{r as ae,j as R,a6 as Jn,g as Ln,b as wr,c2 as ji,h as Ou,ch as Nu,c as Mu,i as ju,dc as Du,cl as Uu,dC as Fu,dD as Hu,ak as Vu,bk as zu,$ as Bu,a7 as Ii,a0 as Zr,aQ as Li,c1 as Ku,N as qu}from"./index-BdVgDdRi.js";import{a as Gu}from"./password-CE9wKiXr.js";import{c as Yu}from"./passkey-CQ9aiU6a.js";import{A as Wu}from"./arrow-right-CftVXFY8.js";import{A as js}from"./arrow-left-Bn4sN42_.js";var Ds={},Us;function Zu(){var bs,ur,Rn,zn,fr,dr,hr,vn,vr,ft,Ur,pn,Ft,tn,pr,Bn,ie,Di,Qr,Ui,Hs,Vs,yr,Ju,ea,ws,ys,mt,Fr,St,Kn,rt,bt,at,wt,nn,qn,Pn,gr,Hr,Vr,gn,xa,oe,zs,Bs,Fi,Ks,Hi,ta,$a,Vi,zi,Ht,mn,Vt,Gn,zr,ka,yi,bn,Ct;if(Us)return Ds;Us=1;const E=!1;var k=Array.isArray,P=Array.prototype.indexOf,J=Array.prototype.includes,$e=Array.from,Ne=Object.keys,T=Object.defineProperty,ge=Object.getOwnPropertyDescriptor,ce=Object.getOwnPropertyDescriptors,ke=Object.prototype,Fe=Array.prototype,fe=Object.getPrototypeOf,se=Object.isExtensible;const Re=()=>{};function Ee(e){for(var t=0;t<e.length;t++)e[t]()}function Z(){var e,t,n=new Promise((r,a)=>{e=r,t=a});return{promise:n,resolve:e,reject:t}}const de=2,vt=4,Te=8,Pt=1<<24,Pe=16,ue=32,Ie=64,yt=128,ze=256,Be=512,le=1024,we=2048,Ke=4096,Me=8192,We=16384,st=32768,Zn=1<<25,It=65536,sn=1<<17,Pa=1<<18,Lt=1<<19,Ia=1<<20,_t=65536,On=1<<21,ln=1<<22,Ot=1<<23,Bt=Symbol("$state"),na=Symbol("component"),Xn=Symbol("legacy props"),ra=Symbol(""),Qn=Symbol("attributes"),_r=Symbol("class"),er=Symbol("style"),yn=Symbol("text"),_n=Symbol("form reset"),xn=new class extends Error{constructor(){super(...arguments);N(this,"name","StaleReactionError");N(this,"message","The reaction that called `getAbortSignal()` was re-run or destroyed")}},kn=!!((bs=globalThis.document)!=null&&bs.contentType)&&globalThis.document.contentType.includes("xml"),En=3,Sn=8;function xr(e){return e===this.v}function kr(e,t){return e!=e?t==t:e!==t||e!==null&&typeof e=="object"||typeof e=="function"}function aa(e){return!kr(e,this.v)}function V(e){throw new Error("https://svelte.dev/e/lifecycle_outside_component")}function xt(){throw new Error("https://svelte.dev/e/async_derived_orphan")}function Nt(e){throw new Error("https://svelte.dev/e/effect_in_teardown")}function Mt(){throw new Error("https://svelte.dev/e/effect_in_unowned_derived")}function Cn(e){throw new Error("https://svelte.dev/e/effect_orphan")}function tr(){throw new Error("https://svelte.dev/e/effect_update_depth_exceeded")}function cn(){throw new Error("https://svelte.dev/e/hydration_failed")}function Er(){throw new Error("https://svelte.dev/e/state_descriptors_fixed")}function qs(){throw new Error("https://svelte.dev/e/state_prototype_fixed")}function Gs(){throw new Error("https://svelte.dev/e/state_unsafe_mutation")}function Ys(){throw new Error("https://svelte.dev/e/svelte_boundary_reset_onerror")}let Ws=!1;const Js=1,Zs=2,La="[",Bi="[!",Ki="[?",qi="]",Nn={},Le=Symbol("uninitialized"),Gi="http://www.w3.org/1999/xhtml",Xs="http://www.w3.org/2000/svg",Qs="http://www.w3.org/1998/Math/MathML",el="@attach";let Je=null;function nr(e){Je=e}function un(e,t=!1,n){Je={p:Je,i:!1,c:null,e:null,s:e,x:null,r:F,l:null}}function fn(e){var t=Je,n=t.e;if(n!==null){t.e=null;for(var r of n)Po(r)}return e!==void 0&&(t.x=e),t.i=!0,Je=t.p,Oa(e)}function Oa(e={}){return T(e,na,{value:!0}),e}function Yi(){return!0}let Mn=[];function Wi(){var e=Mn;Mn=[],Ee(e)}function Kt(e){if(Mn.length===0&&!$r){var t=Mn;queueMicrotask(()=>{t===Mn&&Wi()})}Mn.push(e)}function tl(){for(;Mn.length>0;)Wi()}function nl(){console.warn("https://svelte.dev/e/derived_inert")}function Sr(e){console.warn("https://svelte.dev/e/hydration_mismatch")}function rl(){console.warn("https://svelte.dev/e/select_multiple_invalid_value")}function al(){console.warn("https://svelte.dev/e/svelte_boundary_reset_noop")}let U=!1;function qt(e){U=e}let z;function tt(e){if(e===null)throw Sr(),Nn;return z=e}function jn(){return tt(Yt(z))}function Oe(e){if(U){if(Yt(z)!==null)throw Sr(),Nn;z=e}}function Na(e=1){if(U){for(var t=e,n=z;t--;)n=Yt(n);z=n}}function Ma(e=!0){for(var t=0,n=z;;){if(n.nodeType===Sn){var r=n.data;if(r===qi){if(t===0)return n;t-=1}else(r===La||r===Bi||r[0]==="["&&!isNaN(Number(r.slice(1))))&&(t+=1)}var a=Yt(n);e&&n.remove(),n=a}}function Ji(e){if(!e||e.nodeType!==Sn)throw Sr(),Nn;return e.data}function dn(e){if(typeof e!="object"||e===null||Bt in e||na in e)return e;const t=fe(e);if(t!==ke&&t!==Fe)return e;var n=new Map,r=k(e),a=G(0),o=Fn,l=s=>{if(Fn===o)return s();var f=q,u=Fn;kt(null),Eo(o);var h=s();return kt(f),Eo(u),h};return r&&n.set("length",G(e.length)),new Proxy(e,{defineProperty(s,f,u){(!("value"in u)||u.configurable===!1||u.enumerable===!1||u.writable===!1)&&Er();var h=n.get(f);return h===void 0?l(()=>{var m=G(u.value);return n.set(f,m),m}):C(h,u.value,!0),!0},deleteProperty(s,f){var u=n.get(f);if(u===void 0){if(f in s){const h=l(()=>G(Le));n.set(f,h),Pr(a)}}else C(u,Le),Pr(a);return!0},get(s,f,u){var p;if(f===Bt)return e;var h=n.get(f),m=f in s;if(h===void 0&&(!m||(p=ge(s,f))!=null&&p.writable)&&(h=l(()=>{var b=dn(m?s[f]:Le),w=G(b);return w}),n.set(f,h)),h!==void 0){var g=i(h);return g===Le?void 0:g}return Reflect.get(s,f,u)},getOwnPropertyDescriptor(s,f){var u=Reflect.getOwnPropertyDescriptor(s,f);if(u&&"value"in u){var h=n.get(f);h&&(u.value=i(h))}else if(u===void 0){var m=n.get(f),g=m==null?void 0:m.v;if(m!==void 0&&g!==Le)return{enumerable:!0,configurable:!0,value:g,writable:!0}}return u},has(s,f){var g;if(f===Bt)return!0;var u=n.get(f),h=u!==void 0&&u.v!==Le||Reflect.has(s,f);if(u!==void 0||F!==null&&(!h||(g=ge(s,f))!=null&&g.writable)){u===void 0&&(u=l(()=>{var p=h?dn(s[f]):Le,b=G(p);return b}),n.set(f,u));var m=i(u);if(m===Le)return!1}return h},set(s,f,u,h){var Ce;var m=n.get(f),g=f in s;if(r&&f==="length")for(var p=u;p<m.v;p+=1){var b=n.get(p+"");b!==void 0?C(b,Le):p in s&&(b=l(()=>G(Le)),n.set(p+"",b))}if(m===void 0)(!g||(Ce=ge(s,f))!=null&&Ce.writable)&&(m=l(()=>G(void 0)),C(m,dn(u)),n.set(f,m));else{g=m.v!==Le;var w=l(()=>dn(u));C(m,w)}var H=Reflect.getOwnPropertyDescriptor(s,f);if(H!=null&&H.set&&H.set.call(h,u),!g){if(r&&typeof f=="string"){var M=n.get("length"),X=Number(f);Number.isInteger(X)&&X>=M.v&&C(M,X+1)}Pr(a)}return!0},ownKeys(s){i(a);var f=Reflect.ownKeys(s).filter(m=>{var g=n.get(m);return g===void 0||g.v!==Le});for(var[u,h]of n)h.v!==Le&&!(u in s)&&f.push(u);return f},setPrototypeOf(){qs()}})}function Zi(e){try{if(e!==null&&typeof e=="object"&&Bt in e)return e[Bt]}catch{}return e}function Xi(e,t){return Object.is(Zi(e),Zi(t))}var Dn,ja,Qi,eo,to;function Da(){if(Dn===void 0){Dn=window,ja=document,Qi=/Firefox/.test(navigator.userAgent);var e=Element.prototype,t=Node.prototype,n=Text.prototype;eo=ge(t,"firstChild").get,to=ge(t,"nextSibling").get,se(e)&&(e[_r]=void 0,e[Qn]=null,e[er]=void 0,e.__e=void 0),se(n)&&(n[yn]=void 0)}}function Gt(e=""){return document.createTextNode(e)}function lt(e){return eo.call(e)}function Yt(e){return to.call(e)}function He(e,t){if(!U)return lt(e);var n=lt(z);if(n===null)n=z.appendChild(Gt());else if(t&&n.nodeType!==En){var r=Gt();return n==null||n.before(r),tt(r),r}return t&&ia(n),tt(n),n}function rr(e,t=!1){if(!U){var n=lt(e);return n instanceof Comment&&n.data===""?Yt(n):n}if(t){if((z==null?void 0:z.nodeType)!==En){var r=Gt();return z==null||z.before(r),tt(r),r}ia(z)}return z}function ar(e,t=!1){if(!U)return lt(e);var n=He(e,t);return Oe(e),n}function ye(e,t=1,n=!1){let r=U?z:e;for(var a;t--;)a=r,r=Yt(r);if(!U)return r;if(n){if((r==null?void 0:r.nodeType)!==En){var o=Gt();return r===null?a==null||a.after(o):r.before(o),tt(o),o}ia(r)}return tt(r),r}function il(e){e.textContent=""}function Ua(e,t,n){return t==null||t===Gi?document.createElement(e):document.createElementNS(t,e)}function ia(e){if(e.nodeValue.length<65536)return;let t=e.nextSibling;for(;t!==null&&t.nodeType===En;)t.remove(),e.nodeValue+=t.nodeValue,t=e.nextSibling}function ol(e){var t=F;if(t===null)return q.f|=Ot,e;if((t.f&st)===0&&(t.f&vt)===0)throw e;Wt(e,t)}function Wt(e,t){if(!(t!==null&&(t.f&We)!==0)){for(;t!==null;){if((t.f&yt)!==0&&(t.f&(We|Zn))===0){if((t.f&st)===0)throw e;try{t.b.error(e);return}catch(n){e=n}}t=t.parent}throw e}}const sl=-7169;function Ae(e,t){e.f=e.f&sl|t}function Fa(e){(e.f&Be)!==0||e.deps===null?Ae(e,le):Ae(e,Ke)}function no(e){if(e!==null)for(const t of e)(t.f&de)===0||(t.f&_t)===0||(t.f^=_t,no(t.deps))}function ro(e,t,n){(e.f&we)!==0?t.add(e):(e.f&Ke)!==0&&n.add(e),no(e.deps),Ae(e,le)}function ao(e,t,n){if(e==null)return t(void 0),Re;const r=Or(()=>e.subscribe(t,n));return r.unsubscribe?()=>r.unsubscribe():r}const ir=[];function ll(e,t=Re){let n=null;const r=new Set;function a(s){if(kr(e,s)&&(e=s,n)){const f=!ir.length;for(const u of r)u[1](),ir.push(u,e);if(f){for(let u=0;u<ir.length;u+=2)ir[u][0](ir[u+1]);ir.length=0}}}function o(s){a(s(e))}function l(s,f=Re){const u=[s,f];return r.add(u),r.size===1&&(n=t(a,o)||Re),s(e),()=>{r.delete(u),r.size===0&&n&&(n(),n=null)}}return{set:a,update:o,subscribe:l}}function Cr(e){let t;return ao(e,n=>t=n)(),t}let Ha=Symbol("unmounted");function io(e,t,n){const r=n[t]??(n[t]={store:null,source:wo(void 0),unsubscribe:Re});if(r.store!==e&&!(Ha in n))if(r.unsubscribe(),r.store=e??null,e==null)r.source.v=void 0,r.unsubscribe=Re;else{var a=!0;r.unsubscribe=ao(e,o=>{a?r.source.v=o:C(r.source,o)}),a=!1}return e&&Ha in n?Cr(e):i(r.source)}function cl(){const e={};function t(){fa(()=>{for(var n in e)e[n].unsubscribe();T(e,Ha,{enumerable:!1,value:!0})})}return[e,t]}function ul(e,t){if(t){const n=document.body;e.autofocus=!0,Kt(()=>{document.activeElement===n&&e.focus()})}}let oo=!1;function so(){oo||(oo=!0,document.addEventListener("reset",e=>{Promise.resolve().then(()=>{var t;if(!e.defaultPrevented)for(const n of e.target.elements)(t=n[_n])==null||t.call(n)})},{capture:!0}))}function or(e){var t=q,n=F;kt(null),Zt(null);try{return e()}finally{kt(t),Zt(n)}}function fl(e,t,n,r=n){e.addEventListener(t,()=>or(n));const a=e[_n];a?e[_n]=()=>{a(),r(!0)}:e[_n]=()=>r(!0),so()}function lo(e,t,n,r){const a=Va;var o=e.filter(p=>!p.settled),l=t.map(a);if(n.length===0&&o.length===0){r(l);return}var s=F,f=dl(),u=o.length===1?o[0].promise:o.length>1?Promise.all(o.map(p=>p.promise)):null;function h(p){if((s.f&We)===0){f();try{r([...l,...p])}catch(b){Wt(b,s)}oa()}}var m=co();if(n.length===0){u.then(()=>h([])).finally(m);return}function g(){Promise.all(n.map(p=>hl(p))).then(h).catch(p=>Wt(p,s)).finally(m)}u?u.then(()=>{f(),g(),oa()}):g()}function dl(){var e=F,t=q,n=Je,r=$;return function(o=!0){Zt(e),kt(t),nr(n),o&&(e.f&We)===0&&(r==null||r.activate(),r==null||r.apply())}}function oa(e=!0){Zt(null),kt(null),nr(null),e&&($==null||$.deactivate())}function co(){var e=F,t=e.b,n=$,r=!!(t!=null&&t.is_rendered());return t==null||t.update_pending_count(1,n),n.increment(r,e),()=>{t==null||t.update_pending_count(-1,n),n.decrement(r,e)}}function Va(e){var t=de|we;return F!==null&&(F.f|=Lt),{ctx:Je,deps:null,effects:null,equals:xr,f:t,fn:e,reactions:null,rv:0,v:Le,wv:0,parent:F,ac:null}}const Ar=Symbol("obsolete");function hl(e,t,n){let r=F;r===null&&xt();var a=void 0,o=Rr(Le),l=!q,s=new Set;return Sl(()=>{var p,b;var f=F,u=Z();a=u.promise;try{Promise.resolve(e()).then(u.resolve,w=>{w!==xn&&u.reject(w)}).finally(oa)}catch(w){u.reject(w),oa()}var h=$;if(l){if((f.f&st)!==0)var m=co();if((p=r.b)!=null&&p.is_rendered())(b=h.async_deriveds.get(f))==null||b.reject(Ar);else for(const w of s.values())w.reject(Ar);s.add(u),h.async_deriveds.set(f,u)}const g=(w,H=void 0)=>{m==null||m(),s.delete(u),H!==Ar&&(h.activate(),H?(o.f|=Ot,ca(o,H)):((o.f&Ot)!==0&&(o.f^=Ot),ca(o,w)),h.deactivate())};u.promise.then(g,w=>g(null,w||"unknown"))}),fa(()=>{for(const f of s)f.reject(Ar)}),new Promise(f=>{function u(h){function m(){h===a?f(o):u(a)}h.then(m,m)}u(a)})}function nt(e){const t=Va(e);return xo(t),t}function vl(e){var t=e.effects;if(t!==null){e.effects=null;for(var n=0;n<t.length;n+=1)Ge(t[n])}}function za(e){var t,n=F,r=e.parent;if(!hn&&r!==null&&e.v!==Le&&(r.f&(We|Me))!==0)return nl(),e.v;Zt(r);try{e.f&=~_t,vl(e),t=Ao(e)}finally{Zt(n)}return t}function uo(e){var t=za(e);if(!e.equals(t)&&(e.wv=So(),(!($!=null&&$.is_fork)||e.deps===null)&&($!==null?($.capture(e,t,!0),Tr==null||Tr.capture(e,t,!0)):e.v=t,e.deps===null))){Ae(e,le);return}hn||(qe!==null?(Wa()||$!=null&&$.is_fork)&&qe.set(e,t):Fa(e))}function pl(e){var t;if(e.effects!==null)for(const n of e.effects)(n.teardown||n.ac)&&((t=n.teardown)==null||t.call(n),n.ac!==null&&or(()=>{n.ac.abort(xn),n.ac=null}),n.fn!==null&&(n.teardown=Re),Lr(n,0),Za(n))}function fo(e){if(e.effects!==null)for(const t of e.effects)t.teardown&&t.fn!==null&&cr(t)}let Ba=null,sr=null,$=null,Tr=null,qe=null,Ka=null,$r=!1,qa=!1,lr=null,sa=null;var ho=0;let gl=1;const _a=class _a{constructor(){j(this,ie);N(this,"id",gl++);j(this,ur,!1);N(this,"linked",!0);j(this,Rn,null);j(this,zn,null);N(this,"async_deriveds",new Map);N(this,"current",new Map);N(this,"previous",new Map);j(this,fr,new Set);j(this,dr,new Set);j(this,hr,0);j(this,vn,new Map);j(this,vr,null);j(this,ft,[]);j(this,Ur,[]);j(this,pn,new Set);j(this,Ft,new Set);j(this,tn,new Map);j(this,pr,new Set);N(this,"is_fork",!1);j(this,Bn,!1);sr===null?Ba=sr=this:(L(sr,zn,this),L(this,Rn,sr)),sr=this}skip_effect(t){d(this,tn).has(t)||d(this,tn).set(t,{d:[],m:[]}),d(this,pr).delete(t)}unskip_effect(t,n=r=>this.schedule(r)){var r=d(this,tn).get(t);if(r){d(this,tn).delete(t);for(var a of r.d)Ae(a,we),n(a);for(a of r.m)Ae(a,Ke),n(a)}d(this,pr).add(t)}capture(t,n,r=!1){t.v!==Le&&!this.previous.has(t)&&this.previous.set(t,t.v),(t.f&Ot)===0&&(this.current.set(t,[n,r]),qe==null||qe.set(t,n)),this.is_fork||(t.v=n)}activate(){$=this}deactivate(){$=null,qe=null}flush(){try{qa=!0,$=this,K(this,ie,Qr).call(this)}finally{ho=0,Ka=null,lr=null,sa=null,qa=!1,$=null,qe=null,Jt.clear()}}discard(){var t;for(const n of d(this,dr))n(this);d(this,dr).clear();for(const n of this.async_deriveds.values())n.reject(Ar);K(this,ie,ea).call(this),(t=d(this,vr))==null||t.resolve()}register_created_effect(t){d(this,Ur).push(t)}increment(t,n){if(L(this,hr,d(this,hr)+1),t){let r=d(this,vn).get(n)??0;d(this,vn).set(n,r+1)}}decrement(t,n){if(L(this,hr,d(this,hr)-1),t){let r=d(this,vn).get(n)??0;r===1?d(this,vn).delete(n):d(this,vn).set(n,r-1)}d(this,Bn)||(L(this,Bn,!0),Kt(()=>{L(this,Bn,!1),this.linked&&this.flush()}))}transfer_effects(t,n){for(const r of t)d(this,pn).add(r);for(const r of n)d(this,Ft).add(r);t.clear(),n.clear()}oncommit(t){d(this,fr).add(t)}ondiscard(t){d(this,dr).add(t)}settled(){return(d(this,vr)??L(this,vr,Z())).promise}static ensure(){if($===null){const t=$=new _a;!qa&&!$r&&Kt(()=>{d(t,ur)||t.flush()})}return $}apply(){{qe=null;return}}schedule(t){var a;if(Ka=t,(a=t.b)!=null&&a.is_pending&&(t.f&(vt|Te|Pt))!==0&&(t.f&st)===0){t.b.defer_effect(t);return}for(var n=t;n.parent!==null;){n=n.parent;var r=n.f;if(lr!==null&&n===F&&(q===null||(q.f&de)===0))return;if((r&(Ie|ue))!==0){if((r&le)===0)return;n.f^=le}}d(this,ft).push(n)}};ur=new WeakMap,Rn=new WeakMap,zn=new WeakMap,fr=new WeakMap,dr=new WeakMap,hr=new WeakMap,vn=new WeakMap,vr=new WeakMap,ft=new WeakMap,Ur=new WeakMap,pn=new WeakMap,Ft=new WeakMap,tn=new WeakMap,pr=new WeakMap,Bn=new WeakMap,ie=new WeakSet,Di=function(){if(this.is_fork)return!0;for(const r of d(this,vn).keys()){for(var t=r,n=!1;t.parent!==null;){if(d(this,tn).has(t)){n=!0;break}t=t.parent}if(!n)return!0}return!1},Qr=function(){var f,u,h,m;L(this,ur,!0),ho++>1e3&&(K(this,ie,ea).call(this),ml());for(const g of d(this,pn))d(this,Ft).delete(g),Ae(g,we),this.schedule(g);for(const g of d(this,Ft))Ae(g,Ke),this.schedule(g);const t=d(this,ft);L(this,ft,[]),this.apply();var n=lr=[],r=[],a=sa=[];for(const g of t)try{K(this,ie,Ui).call(this,g,n,r)}catch(p){throw mo(g),K(this,ie,Di).call(this)||this.discard(),p}if($=null,a.length>0){var o=_a.ensure();for(const g of a)o.schedule(g)}if(lr=null,sa=null,K(this,ie,Di).call(this)){K(this,ie,yr).call(this,r),K(this,ie,yr).call(this,n);for(const[g,p]of d(this,tn))go(g,p);a.length>0&&K(f=$,ie,Qr).call(f);return}const l=K(this,ie,Hs).call(this);if(l){K(this,ie,yr).call(this,r),K(this,ie,yr).call(this,n),K(u=l,ie,Vs).call(u,this);return}d(this,pn).clear(),d(this,Ft).clear();for(const g of d(this,fr))g(this);d(this,fr).clear(),Tr=this,vo(r),vo(n),Tr=null,(h=d(this,vr))==null||h.resolve();var s=$;if(d(this,hr)===0&&(d(this,ft).length===0||s!==null)&&K(this,ie,ea).call(this),d(this,ft).length>0)if(s!==null){const g=s;d(g,ft).push(...d(this,ft).filter(p=>!d(g,ft).includes(p)))}else s=this;s!==null&&(Jt.clear(),K(m=s,ie,Qr).call(m))},Ui=function(t,n,r){t.f^=le;for(var a=t.first;a!==null;){var o=a.f,l=(o&(ue|Ie))!==0,s=l&&(o&le)!==0,f=s||(o&Me)!==0||d(this,tn).has(a);if(!f&&a.fn!==null){l?a.f^=le:(o&vt)!==0?n.push(a):Ir(a)&&((o&Pe)!==0&&d(this,Ft).add(a),cr(a));var u=a.first;if(u!==null){a=u;continue}}for(;a!==null;){var h=a.next;if(h!==null){a=h;break}a=a.parent}}},Hs=function(){for(var t=d(this,Rn);t!==null;){if(!t.is_fork){for(const[n,[,r]]of this.current)if(t.current.has(n)&&!r)return t}t=d(t,Rn)}return null},Vs=function(t){var r;for(const[a,o]of t.current)!this.previous.has(a)&&t.previous.has(a)&&this.previous.set(a,t.previous.get(a)),this.current.set(a,o);for(const[a,o]of t.async_deriveds){const l=this.async_deriveds.get(a);l&&o.promise.then(l.resolve).catch(l.reject)}t.async_deriveds.clear(),this.transfer_effects(d(t,pn),d(t,Ft));const n=a=>{var o=a.reactions;if(o!==null&&!((a.f&de)!==0&&(a.f&(we|Ke))===0))for(const f of o){var l=f.f;if((l&de)!==0)n(f);else{var s=f;l&(ln|Pe)&&!this.async_deriveds.has(s)&&(d(this,Ft).delete(s),Ae(s,we),this.schedule(s))}}};for(const a of this.current.keys())n(a);this.oncommit(()=>t.discard()),K(r=t,ie,ea).call(r),$=this,K(this,ie,Qr).call(this)},yr=function(t){for(var n=0;n<t.length;n+=1)ro(t[n],d(this,pn),d(this,Ft))},Ju=function(){var m;for(let g=Ba;g!==null;g=d(g,zn)){var t=g.id<this.id,n=[];for(const[p,[b,w]]of this.current){if(g.current.has(p)){var r=g.current.get(p)[0];if(t&&b!==r)g.current.set(p,[b,w]);else continue}n.push(p)}if(t)for(const[p,b]of this.async_deriveds){const w=g.async_deriveds.get(p);w&&b.promise.then(w.resolve).catch(w.reject)}var a=[...g.current.keys()].filter(p=>!g.current.get(p)[1]);if(!(!d(g,ur)||a.length===0)){var o=a.filter(p=>!this.current.has(p));if(o.length===0)t&&g.discard();else if(n.length>0){if(t)for(const p of d(this,pr))g.unskip_effect(p,b=>{var w;(b.f&(Pe|ln))!==0?g.schedule(b):K(w=g,ie,yr).call(w,[b])});g.activate();var l=new Set,s=new Map;for(var f of n)po(f,o,l,s);s=new Map;var u=[...g.current].filter(([p,b])=>{const w=this.current.get(p);return w?w[0]!==b[0]||w[1]!==b[1]:!0}).map(([p])=>p);if(u.length>0)for(const p of d(this,Ur))(p.f&(We|Me|sn))===0&&Ga(p,u,s)&&((p.f&(ln|Pe))!==0?(Ae(p,we),g.schedule(p)):d(g,pn).add(p));if(d(g,ft).length>0&&!d(g,Bn)){g.apply();for(var h of d(g,ft))K(m=g,ie,Ui).call(m,h,[],[]);L(g,ft,[])}g.deactivate()}}}},ea=function(){if(this.linked){var t=d(this,Rn),n=d(this,zn);t===null?Ba=n:L(t,zn,n),n===null?sr=t:L(n,Rn,t),this.linked=!1}};let An=_a;function he(e){var t=$r;$r=!0;try{for(var n;;){if(tl(),$===null)return n;$.flush()}}finally{$r=t}}function ml(){try{tr()}catch(e){Wt(e,Ka)}}let jt=null;function vo(e){var t=e.length;if(t!==0){for(var n=0;n<t;){var r=e[n++];if((r.f&(We|Me))===0&&Ir(r)&&(jt=new Set,cr(r),r.deps===null&&r.first===null&&r.nodes===null&&r.teardown===null&&r.ac===null&&No(r),(jt==null?void 0:jt.size)>0)){Jt.clear();for(const a of jt){if((a.f&(We|Me))!==0)continue;const o=[a];let l=a.parent;for(;l!==null;)jt.has(l)&&(jt.delete(l),o.push(l)),l=l.parent;for(let s=o.length-1;s>=0;s--){const f=o[s];(f.f&(We|Me))===0&&cr(f)}}jt.clear()}}jt=null}}function po(e,t,n,r){if(!n.has(e)&&(n.add(e),e.reactions!==null))for(const a of e.reactions){const o=a.f;(o&de)!==0?po(a,t,n,r):(o&(ln|Pe))!==0&&(o&we)===0&&Ga(a,t,r)&&(Ae(a,we),Ya(a))}}function Ga(e,t,n){const r=n.get(e);if(r!==void 0)return r;if(e.deps!==null)for(const a of e.deps){if(J.call(t,a))return!0;if((a.f&de)!==0&&Ga(a,t,n))return n.set(a,!0),!0}return n.set(e,!1),!1}function Ya(e){$.schedule(e)}function go(e,t){if(!((e.f&ue)!==0&&(e.f&le)!==0)){(e.f&we)!==0?t.d.push(e):(e.f&Ke)!==0&&t.m.push(e),Ae(e,le);for(var n=e.first;n!==null;)go(n,t),n=n.next}}function mo(e){Ae(e,le);for(var t=e.first;t!==null;)mo(t),t=t.next}let la=new Set;const Jt=new Map;let bo=!1;function Rr(e,t){var n={f:0,v:e,reactions:null,equals:xr,rv:0,wv:0};return n}function G(e,t){const n=Rr(e);return xo(n),n}function wo(e,t=!1,n=!0){const r=Rr(e);return t||(r.equals=aa),r}function C(e,t,n=!1){q!==null&&(!Dt||(q.f&sn)!==0)&&Yi()&&(q.f&(de|Pe|ln|sn))!==0&&(Xt===null||!Xt.has(e))&&Gs();let r=n?dn(t):t;return ca(e,r,sa)}function ca(e,t,n=null){if(!e.equals(t)){hn?Jt.set(e,t):Jt.has(e)||Jt.set(e,e.v);var r=An.ensure();if(r.capture(e,t),(e.f&de)!==0){const a=e;(e.f&we)!==0&&za(a),qe===null&&Fa(a)}e.wv=So(),yo(e,we,n),F!==null&&(F.f&le)!==0&&(F.f&(ue|Ie))===0&&(Et===null?wl([e]):Et.push(e)),!r.is_fork&&la.size>0&&!bo&&bl()}return t}function bl(){bo=!1;for(const e of la){(e.f&le)!==0&&Ae(e,Ke);let t;try{t=Ir(e)}catch{t=!0}t&&cr(e)}la.clear()}function Pr(e){C(e,e.v+1)}function yo(e,t,n){var r=e.reactions;if(r!==null)for(var a=r.length,o=0;o<a;o++){var l=r[o],s=l.f,f=(s&we)===0;if(f&&Ae(l,t),(s&sn)!==0)la.add(l);else if((s&de)!==0){var u=l;qe==null||qe.delete(u),(s&_t)===0&&(s&Be&&(F===null||(F.f&On)===0)&&(l.f|=_t),yo(u,Ke,n))}else if(f){var h=l;(s&Pe)!==0&&jt!==null&&jt.add(h),n!==null?n.push(h):Ya(h)}}}let ua=!1,hn=!1;function _o(e){hn=e}let q=null,Dt=!1;function kt(e){q=e}let F=null;function Zt(e){F=e}let Xt=null;function xo(e){q!==null&&(Xt??(Xt=new Set)).add(e)}let ct=null,pt=0,Et=null;function wl(e){Et=e}let ko=1,Un=0,Fn=Un;function Eo(e){Fn=e}function So(){return++ko}function Ir(e){var t=e.f;if((t&we)!==0)return!0;if(t&de&&(e.f&=~_t),(t&Ke)!==0){for(var n=e.deps,r=n.length,a=0;a<r;a++){var o=n[a];if(Ir(o)&&uo(o),o.wv>e.wv)return!0}(t&Be)!==0&&qe===null&&Ae(e,le)}return!1}function Co(e,t,n=!0){var r=e.reactions;if(r!==null&&!(Xt!==null&&Xt.has(e)))for(var a=0;a<r.length;a++){var o=r[a];(o.f&de)!==0?Co(o,t,!1):t===o&&(n?Ae(o,we):(o.f&le)!==0&&Ae(o,Ke),Ya(o))}}function Ao(e){var t=ct,n=pt,r=Et,a=q,o=Xt,l=Je,s=Dt,f=Fn,u=e.f;ct=null,pt=0,Et=null,q=(u&(ue|Ie))===0?e:null,Xt=null,nr(e.ctx),Dt=!1,Fn=++Un,e.ac!==null&&(or(()=>{e.ac.abort(xn)}),e.ac=null);try{e.f|=On;var h=e.fn,m=h();e.f|=st;var g=To(e);if(Yi()&&Et!==null&&!Dt&&g!==null&&(e.f&(de|Ke|we))===0)for(var p=0;p<Et.length;p++)Co(Et[p],e);if(a!==null&&a!==e){if(Un++,a.deps!==null)for(let b=0;b<n;b+=1)a.deps[b].rv=Un;if(t!==null)for(const b of t)b.rv=Un;Et!==null&&(r===null?r=Et:r.push(...Et))}return(e.f&Ot)!==0&&(e.f^=Ot),m}catch(b){return To(e),ol(b)}finally{e.f^=On,ct=t,pt=n,Et=r,q=a,Xt=o,nr(l),Dt=s,Fn=f}}function To(e){var a;var t=e.deps,n=$==null?void 0:$.is_fork;if(ct!==null){var r;if(n||Lr(e,pt),t!==null&&pt>0)for(t.length=pt+ct.length,r=0;r<ct.length;r++)t[pt+r]=ct[r];else e.deps=t=ct;if(Wa()&&(e.f&Be)!==0)for(r=pt;r<t.length;r++)((a=t[r]).reactions??(a.reactions=[])).push(e)}else!n&&t!==null&&pt<t.length&&(Lr(e,pt),t.length=pt);return t}function yl(e,t){let n=t.reactions;if(n!==null){var r=P.call(n,e);if(r!==-1){var a=n.length-1;a===0?n=t.reactions=null:(n[r]=n[a],n.pop())}}if(n===null&&(t.f&de)!==0&&(ct===null||!J.call(ct,t))){var o=t;(o.f&Be)!==0&&(o.f^=Be,o.f&=~_t),o.v!==Le&&Fa(o),o.ac!==null&&or(()=>{o.ac.abort(xn),o.ac=null,Ae(o,we)}),pl(o),Lr(o,0)}}function Lr(e,t){var n=e.deps;if(n!==null)for(var r=t;r<n.length;r++)yl(e,n[r])}function cr(e){var t=e.f;if((t&We)===0){Ae(e,le);var n=F,r=ua;F=e,ua=(t&(ue|Ie))===0;try{(t&(Pe|Pt))!==0?Cl(e):Za(e),Lo(e);var a=Ao(e);e.teardown=typeof a=="function"?a:null,e.wv=ko;var o;E&&Ws&&(e.f&we)!==0&&e.deps}finally{ua=r,F=n}}}async function Hn(){await Promise.resolve(),he()}function i(e){var t=e.f,n=(t&de)!==0;if(q!==null&&!Dt){var r=F!==null&&(F.f&We)!==0;if(!r&&(Xt===null||!Xt.has(e))){var a=q.deps;if((q.f&On)!==0)e.rv<Un&&(e.rv=Un,ct===null&&a!==null&&a[pt]===e?pt++:ct===null?ct=[e]:ct.push(e));else{q.deps??(q.deps=[]),J.call(q.deps,e)||q.deps.push(e);var o=e.reactions;o===null?e.reactions=[q]:J.call(o,q)||o.push(q)}}}if(hn&&Jt.has(e))return Jt.get(e);if(n){var l=e;if(hn){var s=l.v;return((l.f&le)===0&&l.reactions!==null||Ro(l))&&(s=za(l)),Jt.set(l,s),s}var f=(l.f&Be)===0&&!Dt&&q!==null&&(ua||(q.f&Be)!==0),u=(l.f&st)===0;Ir(l)&&(f&&(l.f|=Be),uo(l)),f&&!u&&(fo(l),$o(l))}if(qe!=null&&qe.has(e))return qe.get(e);if((e.f&Ot)!==0)throw e.v;return e.v}function $o(e){if(e.f|=Be,e.deps!==null)for(const t of e.deps)(t.reactions??(t.reactions=[])).push(e),(t.f&de)!==0&&(t.f&Be)===0&&(fo(t),$o(t))}function Ro(e){if(e.v===Le)return!0;if(e.deps===null)return!1;for(const t of e.deps)if(Jt.has(t)||(t.f&de)!==0&&Ro(t))return!0;return!1}function Or(e){var t=Dt;try{return Dt=!0,e()}finally{Dt=t}}function _l(e){F===null&&(q===null&&Cn(),Mt()),hn&&Nt()}function xl(e,t){var n=t.last;n===null?t.last=t.first=e:(n.next=e,e.prev=n,t.last=e)}function Ut(e,t){var n=F;n!==null&&(n.f&Me)!==0&&(e|=Me);var r={ctx:Je,deps:null,nodes:null,f:e|we|Be,first:null,fn:t,last:null,next:null,parent:n,b:n&&n.b,prev:null,teardown:null,wv:0,ac:null};$==null||$.register_created_effect(r);var a=r;if((e&vt)!==0)lr!==null?lr.push(r):An.ensure().schedule(r);else if(t!==null){try{cr(r)}catch(l){throw Ge(r),l}a.deps===null&&a.teardown===null&&a.nodes===null&&a.first===a.last&&(a.f&Lt)===0&&(a=a.first,(e&Pe)!==0&&(e&It)!==0&&a!==null&&(a.f|=It))}if(a!==null&&(a.parent=n,n!==null&&xl(a,n),q!==null&&(q.f&de)!==0&&(e&Ie)===0)){var o=q;(o.effects??(o.effects=[])).push(a)}return r}function Wa(){return q!==null&&!Dt}function fa(e){const t=Ut(Te,null);return Ae(t,le),t.teardown=e,t}function ut(e){_l();var t=F.f,n=!q&&(t&ue)!==0&&Je!==null&&!Je.i;if(n){var r=Je;(r.e??(r.e=[])).push(e)}else return Po(e)}function Po(e){return Ut(vt|Ia,e)}function kl(e){An.ensure();const t=Ut(Ie|Lt,e);return()=>{Ge(t)}}function El(e){An.ensure();const t=Ut(Ie|Lt,e);return(n={})=>new Promise(r=>{n.outro?Mr(t,()=>{Ge(t),r(void 0)}):(Ge(t),r(void 0))})}function Ja(e){return Ut(vt,e)}function Sl(e){return Ut(ln|Lt,e)}function da(e,t=0){return Ut(Te|t,e)}function Ze(e,t=[],n=[],r=[]){lo(r,t,n,a=>{Ut(Te,()=>{e(...a.map(i))})})}function Nr(e,t=0){var n=Ut(Pe|t,e);return n}function Io(e,t=0){var n=Ut(Pt|t,e);return n}function Qt(e){return Ut(ue|Lt,e)}function Lo(e){var t=e.teardown;if(t!==null){const n=hn,r=q;_o(!0),kt(null);try{t.call(null)}catch(a){Wt(a,e.parent)}finally{_o(n),kt(r)}}}function Za(e,t=!1){var n=e.first;for(e.first=e.last=null;n!==null;){const a=n.ac;a!==null&&or(()=>{a.abort(xn)});var r=n.next;(n.f&Ie)!==0?n.parent=null:Ge(n,t),n=r}}function Cl(e){for(var t=e.first;t!==null;){var n=t.next;(t.f&ue)===0&&Ge(t),t=n}}function Ge(e,t=!0){var n=!1;(t||(e.f&Pa)!==0)&&e.nodes!==null&&e.nodes.end!==null&&(Oo(e.nodes.start,e.nodes.end),n=!0),e.f|=Zn,Za(e,t&&!n),Lr(e,0);var r=e.nodes&&e.nodes.t;if(r!==null)for(const o of r)o.stop();Lo(e),e.f^=Zn,e.f|=We;var a=e.parent;a!==null&&a.first!==null&&No(e),e.next=e.prev=e.teardown=e.ctx=e.deps=e.fn=e.nodes=e.ac=e.b=null}function Oo(e,t){for(;e!==null;){var n=e===t?null:Yt(e);e.remove(),e=n}}function No(e){var t=e.parent,n=e.prev,r=e.next;n!==null&&(n.next=r),r!==null&&(r.prev=n),t!==null&&(t.first===e&&(t.first=r),t.last===e&&(t.last=n))}function Mr(e,t,n=!0){var r=[];e.f|=ze,Mo(e,r,!0);var a=()=>{n&&Ge(e),t&&t()},o=r.length;if(o>0){var l=()=>--o||a();for(var s of r)s.out(l)}else a()}function Mo(e,t,n){if((e.f&Me)===0){e.f^=Me;var r=e.nodes&&e.nodes.t;if(r!==null)for(const s of r)(s.is_global||n)&&t.push(s);for(var a=e.first;a!==null;){var o=a.next;if((a.f&Ie)===0){var l=(a.f&It)!==0||(a.f&ue)!==0&&(e.f&Pe)!==0;Mo(a,t,l?n:!1)}a=o}}}function jo(e){e.f&=~ze,Do(e,!0)}function Do(e,t){if((e.f&ze)===0&&(e.f&Me)!==0){e.f^=Me,(e.f&le)===0&&(Ae(e,we),An.ensure().schedule(e));for(var n=e.first;n!==null;){var r=n.next,a=(n.f&It)!==0||(n.f&ue)!==0;Do(n,a?t:!1),n=r}var o=e.nodes&&e.nodes.t;if(o!==null)for(const l of o)(l.is_global||t)&&l.in()}}function Uo(e,t){if(e.nodes)for(var n=e.nodes.start,r=e.nodes.end;n!==null;){var a=n===r?null:Yt(n);t.append(n),n=a}}function Al(e){let t=0,n=Rr(0),r;return()=>{Wa()&&(i(n),da(()=>(t===0&&(r=Or(()=>e(()=>Pr(n)))),t+=1,()=>{Kt(()=>{t-=1,t===0&&(r==null||r(),r=void 0,Pr(n))})})))}}function Fo(e){const t={get:n=>Cr(t.store)[n],set:(n,r)=>{typeof n=="string"?Object.assign(Cr(t.store),{[n]:r}):Object.assign(Cr(t.store),n),t.store.set(Cr(t.store))},store:ll(e)};return t}globalThis.$altcha=globalThis.$altcha||{algorithms:new Map,defaults:Fo({}),i18n:Fo({}),instances:new Set,plugins:new Set};const Tl={ariaLinkLabel:"Altcha (official website)",cancel:"Cancel",enterCode:"Enter code",enterCodeAria:"Enter code you hear. Press Space to play audio.",enterCodeFromImage:"To proceed, please enter the code from the image below.",error:"Verification failed. Try again later.",expired:"Verification expired. Try again.",footer:'Protected by <a href="https://altcha.org/" target="_blank" rel="noopener" aria-label="Altcha (official website, opens in new tab)">ALTCHA</a>',getAudioChallenge:"Get an audio challenge",label:"I'm not a robot",loading:"Loading...",reload:"Reload",verify:"Verify",verificationRequired:"Verification required!",verified:"Verified",verifying:"Verifying...",waitAlert:"Verifying... please wait."};globalThis.$altcha.i18n.set("en",Tl);const $l="5";typeof window<"u"&&((ws=window.__svelte??(window.__svelte={})).v??(ws.v=new Set)).add($l);const Vn=Symbol("events"),Ho=new Set,Xa=new Set;function Vo(e,t,n,r={}){function a(o){if(r.capture||ti.call(t,o),!o.cancelBubble)return or(()=>n==null?void 0:n.call(this,o))}return e.startsWith("pointer")||e.startsWith("touch")||e==="wheel"?Kt(()=>{t.addEventListener(e,a,r)}):t.addEventListener(e,a,r),a}function je(e,t,n,r,a){var o={capture:r,passive:a},l=Vo(e,t,n,o);(t===document.body||t===window||t===document||t instanceof HTMLMediaElement)&&fa(()=>{t.removeEventListener(e,l,o)})}function ha(e,t,n){(t[Vn]??(t[Vn]={}))[e]=n}function va(e){for(var t=0;t<e.length;t++)Ho.add(e[t]);for(var n of Xa)n(e)}let Qa=null,ei=!1;function ti(e){var w,H;var t=this,n=t.ownerDocument,r=e.type,a=((w=e.composedPath)==null?void 0:w.call(e))||[],o=a[0]||e.target;Qa=e,ei||(ei=!0,setTimeout(()=>{ei=!1,Qa=null}));var l=0,s=Qa===e&&e[Vn];if(s){var f=a.indexOf(s);if(f!==-1&&(t===document||t===window)){e[Vn]=t;return}var u=a.indexOf(t);if(u===-1)return;f<=u&&(l=f)}if(o=a[l]||e.target,o!==t){T(e,"currentTarget",{configurable:!0,get(){return o||n}});var h=q,m=F;kt(null),Zt(null);try{for(var g,p=[];o!==null&&o!==t;){try{var b=(H=o[Vn])==null?void 0:H[r];b!=null&&(!o.disabled||e.target===o)&&b.call(o,e)}catch(M){g?p.push(M):g=M}if(e.cancelBubble)break;l++,o=l<a.length?a[l]:null}if(g){for(let M of p)queueMicrotask(()=>{throw M});throw g}}finally{e[Vn]=t,delete e.currentTarget,kt(h),Zt(m)}}}const ni=((ys=globalThis==null?void 0:globalThis.window)==null?void 0:ys.trustedTypes)&&globalThis.window.trustedTypes.createPolicy("svelte-trusted-html",{createHTML:e=>e});function Rl(e){return(ni==null?void 0:ni.createHTML(e))??e}function zo(e){var t=Ua("template");return t.innerHTML=Rl(e.replaceAll("<!>","<!---->")),t.content}function gt(e,t){var n=F;n.nodes===null&&(n.nodes={start:e,end:t,a:null,t:null})}function Se(e,t){var n=(t&Js)!==0,r=(t&Zs)!==0,a,o=!e.startsWith("<!>");return()=>{if(U)return gt(z,null),z;a===void 0&&(a=zo(o?e:"<!>"+e),n||(a=lt(a)));var l=r||Qi?document.importNode(a,!0):a.cloneNode(!0);if(n){var s=lt(l),f=l.lastChild;gt(s,f)}else gt(l,l);return l}}function Pl(e,t,n="svg"){var r=!e.startsWith("<!>"),a=`<${n}>${r?e:"<!>"+e}</${n}>`,o;return()=>{if(U)return gt(z,null),z;if(!o){var l=zo(a),s=lt(l);o=lt(s)}var f=o.cloneNode(!0);return gt(f,f),f}}function ri(e,t){return Pl(e,t,"svg")}function pa(e=""){if(!U){var t=Gt(e+"");return gt(t,t),t}var n=z;return n.nodeType!==En?(n.before(n=Gt()),tt(n)):ia(n),gt(n,n),n}function Bo(){if(U)return gt(z,null),z;var e=document.createDocumentFragment(),t=document.createComment(""),n=Gt();return e.append(t,n),gt(t,n),e}function Y(e,t){if(U){var n=F;((n.f&st)===0||n.nodes.end===null)&&(n.nodes.end=z),jn();return}e!==null&&e.before(t)}function Il(e){return e.endsWith("capture")&&e!=="gotpointercapture"&&e!=="lostpointercapture"}const Ll=["beforeinput","click","change","dblclick","contextmenu","focusin","focusout","input","keydown","keyup","mousedown","mousemove","mouseout","mouseover","mouseup","pointerdown","pointermove","pointerout","pointerover","pointerup","touchend","touchmove","touchstart"];function Ol(e){return Ll.includes(e)}const Nl={formnovalidate:"formNoValidate",ismap:"isMap",nomodule:"noModule",playsinline:"playsInline",readonly:"readOnly",defaultvalue:"defaultValue",defaultchecked:"defaultChecked",srcobject:"srcObject",novalidate:"noValidate",allowfullscreen:"allowFullscreen",disablepictureinpicture:"disablePictureInPicture",disableremoteplayback:"disableRemotePlayback"};function Ml(e){return e=e.toLowerCase(),Nl[e]??e}const jl=["touchstart","touchmove"];function Dl(e){return jl.includes(e)}var Ul=It|Lt;function Fl(e,t,n,r){new Hl(e,t,n,r)}class Hl{constructor(t,n,r,a){j(this,oe);N(this,"parent");N(this,"is_pending",!1);N(this,"transform_error");j(this,mt);j(this,Fr,U?z:null);j(this,St);j(this,Kn);j(this,rt);j(this,bt,null);j(this,at,null);j(this,wt,null);j(this,nn,null);j(this,qn,0);j(this,Pn,0);j(this,gr,!1);j(this,Hr,new Set);j(this,Vr,new Set);j(this,gn,null);j(this,xa,Al(()=>(L(this,gn,Rr(d(this,qn))),()=>{L(this,gn,null)})));var o;L(this,mt,t),L(this,St,n),L(this,Kn,l=>{var s=F;s.b=this,s.f|=yt,r(l)}),this.parent=F.b,this.transform_error=a??((o=this.parent)==null?void 0:o.transform_error)??(l=>l),L(this,rt,Nr(()=>{if(U){const l=d(this,Fr);jn();const s=l.data===Bi;if(l.data.startsWith(Ki)){const u=JSON.parse(l.data.slice(Ki.length));K(this,oe,Bs).call(this,u)}else s?K(this,oe,Ks).call(this):K(this,oe,zs).call(this)}else K(this,oe,Hi).call(this)},Ul)),U&&L(this,mt,z)}defer_effect(t){ro(t,d(this,Hr),d(this,Vr))}is_rendered(){return!this.is_pending&&(!this.parent||this.parent.is_rendered())}has_pending_snippet(){return!!d(this,St).pending}update_pending_count(t,n){K(this,oe,Vi).call(this,t,n),L(this,qn,d(this,qn)+t),!(!d(this,gn)||d(this,gr))&&(L(this,gr,!0),Kt(()=>{L(this,gr,!1),d(this,gn)&&ca(d(this,gn),d(this,qn))}))}get_effect_pending(){return d(this,xa).call(this),i(d(this,gn))}error(t){if(!d(this,St).onerror&&!d(this,St).failed)throw t;$!=null&&$.is_fork?(d(this,bt)&&$.skip_effect(d(this,bt)),d(this,at)&&$.skip_effect(d(this,at)),d(this,wt)&&$.skip_effect(d(this,wt)),$.oncommit(()=>{K(this,oe,zi).call(this,t)})):K(this,oe,zi).call(this,t)}}mt=new WeakMap,Fr=new WeakMap,St=new WeakMap,Kn=new WeakMap,rt=new WeakMap,bt=new WeakMap,at=new WeakMap,wt=new WeakMap,nn=new WeakMap,qn=new WeakMap,Pn=new WeakMap,gr=new WeakMap,Hr=new WeakMap,Vr=new WeakMap,gn=new WeakMap,xa=new WeakMap,oe=new WeakSet,zs=function(){try{L(this,bt,Qt(()=>d(this,Kn).call(this,d(this,mt))))}catch(t){this.error(t)}},Bs=function(t){const n=d(this,St).failed,{reset:r,invoke_onerror:a}=K(this,oe,Fi).call(this,t);Kt(a),n&&L(this,wt,Qt(()=>{n(d(this,mt),()=>t,()=>r)}))},Fi=function(t){var n=!1,r=!1;const a=()=>{if(n){al();return}n=!0,r&&Ys(),d(this,wt)!==null&&Mr(d(this,wt),()=>{L(this,wt,null)}),K(this,oe,$a).call(this,()=>{K(this,oe,Hi).call(this)})};return{reset:a,invoke_onerror:()=>{var l,s;try{r=!0,(s=(l=d(this,St)).onerror)==null||s.call(l,t,a),r=!1}catch(f){Wt(f,d(this,rt)&&d(this,rt).parent)}}}},Ks=function(){const t=d(this,St).pending;t&&(this.is_pending=!0,L(this,at,Qt(()=>t(d(this,mt)))),Kt(()=>{var n=L(this,nn,document.createDocumentFragment()),r=Gt(),a=!1;if(n.append(r),L(this,bt,K(this,oe,$a).call(this,()=>{try{return Qt(()=>d(this,Kn).call(this,r))}catch(o){try{this.error(o),a=!0}catch(l){Wt(l,d(this,rt).parent)}return null}})),d(this,bt)===null){L(this,nn,null),a&&K(this,oe,ta).call(this,$);return}d(this,Pn)===0&&(d(this,mt).before(n),L(this,nn,null),Mr(d(this,at),()=>{L(this,at,null)}),K(this,oe,ta).call(this,$))}))},Hi=function(){try{if(this.is_pending=this.has_pending_snippet(),L(this,Pn,0),L(this,qn,0),L(this,bt,Qt(()=>{d(this,Kn).call(this,d(this,mt))})),d(this,Pn)>0){var t=L(this,nn,document.createDocumentFragment());Uo(d(this,bt),t);const n=d(this,St).pending;L(this,at,Qt(()=>n(d(this,mt))))}else K(this,oe,ta).call(this,$)}catch(n){this.error(n)}},ta=function(t){this.is_pending=!1,t.transfer_effects(d(this,Hr),d(this,Vr))},$a=function(t){var n=F,r=q,a=Je;Zt(d(this,rt)),kt(d(this,rt)),nr(d(this,rt).ctx);try{return An.ensure(),t()}finally{Zt(n),kt(r),nr(a)}},Vi=function(t,n){var r;if(!this.has_pending_snippet()){this.parent&&K(r=this.parent,oe,Vi).call(r,t,n);return}L(this,Pn,d(this,Pn)+t),d(this,Pn)===0&&(K(this,oe,ta).call(this,n),d(this,at)&&Mr(d(this,at),()=>{L(this,at,null)}),d(this,nn)&&(d(this,mt).before(d(this,nn)),L(this,nn,null)))},zi=function(t){d(this,bt)&&(Ge(d(this,bt)),L(this,bt,null)),d(this,at)&&(Ge(d(this,at)),L(this,at,null)),d(this,wt)&&(Ge(d(this,wt)),L(this,wt,null)),U&&(tt(d(this,Fr)),Na(),tt(Ma()));let n=d(this,St).failed;const r=a=>{const{reset:o,invoke_onerror:l}=K(this,oe,Fi).call(this,a);l(),n&&L(this,wt,K(this,oe,$a).call(this,()=>{try{return Qt(()=>{var s=F;s.b=this,s.f|=yt,n(d(this,mt),()=>a,()=>o)})}catch(s){return Wt(s,d(this,rt).parent),null}}))};Kt(()=>{var a;try{a=this.transform_error(t)}catch(o){Wt(o,d(this,rt)&&d(this,rt).parent);return}a!==null&&typeof a=="object"&&typeof a.then=="function"?a.then(r,o=>Wt(o,d(this,rt)&&d(this,rt).parent)):r(a)})};function en(e,t){var n=t==null?"":typeof t=="object"?`${t}`:t;n!==(e[yn]??(e[yn]=e.nodeValue))&&(e[yn]=n,e.nodeValue=`${n}`)}function Ko(e,t){return qo(e,t)}function Vl(e,t){Da(),t.intro=t.intro??!1;const n=t.target,r=U,a=z;try{for(var o=lt(n);o&&(o.nodeType!==Sn||o.data!==La);)o=Yt(o);if(!o)throw Nn;qt(!0),tt(o);const l=qo(e,{...t,anchor:o});return qt(!1),l}catch(l){if(l instanceof Error&&l.message.split(`
`).some(s=>s.startsWith("https://svelte.dev/e/")))throw l;return l!==Nn&&console.warn("Failed to hydrate: ",l),t.recover===!1&&cn(),Da(),il(n),qt(!1),Ko(e,t)}finally{qt(r),tt(a)}}const ga=new Map;function qo(e,{target:t,anchor:n,props:r={},events:a,context:o,intro:l=!0,transformError:s}){Da();var f=void 0,u=El(()=>{var h=n??t.appendChild(Gt());Fl(h,{pending:()=>{}},p=>{un({});var b=Je;if(o&&(b.c=o),a&&(r.$$events=a),U&&gt(p,null),f=e(p,r)||Oa(),U&&(F.nodes.end=z,z===null||z.nodeType!==Sn||z.data!==qi))throw Sr(),Nn;fn()},s);var m=new Set,g=p=>{for(var b=0;b<p.length;b++){var w=p[b];if(!m.has(w)){m.add(w);var H=Dl(w);for(const Ce of[t,document]){var M=ga.get(Ce);M===void 0&&(M=new Map,ga.set(Ce,M));var X=M.get(w);X===void 0?(Ce.addEventListener(w,ti,{passive:H}),M.set(w,1)):M.set(w,X+1)}}}};return g($e(Ho)),Xa.add(g),()=>{var H;for(var p of m)for(const M of[t,document]){var b=ga.get(M),w=b.get(p);--w==0?(M.removeEventListener(p,ti),b.delete(p),b.size===0&&ga.delete(M)):b.set(p,w)}Xa.delete(g),h!==n&&((H=h.parentNode)==null||H.removeChild(h))}});return ai.set(f,u),f}let ai=new WeakMap;function zl(e,t){const n=ai.get(e);return n?(ai.delete(e),n(t)):Promise.resolve()}class ma{constructor(t,n=!0){N(this,"anchor");j(this,Ht,new Map);j(this,mn,new Map);j(this,Vt,new Map);j(this,Gn,new Set);j(this,zr,!0);j(this,ka,t=>{if(d(this,Ht).has(t)){var n=d(this,Ht).get(t),r=d(this,mn).get(n);if(r)jo(r),d(this,Gn).delete(n);else{var a=d(this,Vt).get(n);a&&(jo(a.effect),d(this,mn).set(n,a.effect),d(this,Vt).delete(n),a.fragment.lastChild.remove(),this.anchor.before(a.fragment),r=a.effect)}for(const[o,l]of d(this,Ht)){if(d(this,Ht).delete(o),o===t)break;const s=d(this,Vt).get(l);s&&(Ge(s.effect),d(this,Vt).delete(l))}for(const[o,l]of d(this,mn)){if(o===n||d(this,Gn).has(o))continue;const s=()=>{if(Array.from(d(this,Ht).values()).includes(o)){var u=document.createDocumentFragment();Uo(l,u),u.append(Gt()),d(this,Vt).set(o,{effect:l,fragment:u})}else Ge(l);d(this,Gn).delete(o),d(this,mn).delete(o)};d(this,zr)||!r?(d(this,Gn).add(o),Mr(l,s,!1)):s()}}});j(this,yi,t=>{d(this,Ht).delete(t);const n=Array.from(d(this,Ht).values());for(const[r,a]of d(this,Vt))n.includes(r)||(Ge(a.effect),d(this,Vt).delete(r))});this.anchor=t,L(this,zr,n)}ensure(t,n){var r=$;n&&!d(this,mn).has(t)&&!d(this,Vt).has(t)&&d(this,mn).set(t,Qt(()=>n(this.anchor))),d(this,Ht).set(r,t),U&&(this.anchor=z),d(this,ka).call(this,r)}}Ht=new WeakMap,mn=new WeakMap,Vt=new WeakMap,Gn=new WeakMap,zr=new WeakMap,ka=new WeakMap,yi=new WeakMap;function Bl(e,t,...n){var r=new ma(e);Nr(()=>{const a=t()??null;r.ensure(a,a&&(o=>a(o,...n)))},It)}function ii(e){Je===null&&V(),ut(()=>{const t=Or(e);if(typeof t=="function")return t})}function De(e,t,n=!1){var r;U&&(r=z,jn());var a=new ma(e),o=n?It:0;function l(s,f){if(U){var u=Ji(r);if(s!==parseInt(u.substring(1))){var h=Ma();tt(h),a.anchor=h,qt(!1),a.ensure(s,f),qt(!0);return}}a.ensure(s,f)}Nr(()=>{var s=!1;t((f,u=0)=>{s=!0,l(u,f)}),s||l(-1,null)},o)}const Kl=Symbol("NaN");function ql(e,t,n){U&&jn();var r=new ma(e);Nr(()=>{var a=t();a!==a&&(a=Kl),r.ensure(a,n)})}function Go(e,t,n=!1,r=!1,a=!1,o=!1){var l=e,s="";if(n){var f=e;U&&(l=tt(lt(f)))}Ze(()=>{var u=F;if(s===(s=t()??"")){U&&jn();return}if(n&&!U){u.nodes=null,f.innerHTML=s,s!==""&&gt(lt(f),f.lastChild);return}if(u.nodes!==null&&(Oo(u.nodes.start,u.nodes.end),u.nodes=null),s!==""){if(U){z.data;for(var h=jn(),m=h;h!==null&&(h.nodeType!==Sn||h.data!=="");)m=h,h=Yt(h);if(h===null)throw Sr(),Nn;gt(z,m),l=tt(h);return}var g=r?Xs:a?Qs:void 0,p=Ua(r?"svg":a?"math":"template",g);p.innerHTML=s;var b=r||a?p:p.content;if(gt(lt(b),b.lastChild),r||a)for(;lt(b);)l.before(lt(b));else l.before(b)}})}function Gl(e,t,n){var r;U&&(r=z,jn());var a=new ma(e);Nr(()=>{var o=t()??null;if(U){var l=Ji(r),s=l===La,f=o!==null;if(s!==f){var u=Ma();tt(u),a.anchor=u,qt(!1),a.ensure(o,o&&(h=>n(h,o))),qt(!0);return}}a.ensure(o,o&&(h=>n(h,o)))},It)}function Yl(e,t){var n=void 0,r;Io(()=>{n!==(n=t())&&(r&&(Ge(r),r=null),n&&(r=Qt(()=>{Ja(()=>n(e))})))})}function Yo(e){var t,n,r="";if(typeof e=="string"||typeof e=="number")r+=e;else if(typeof e=="object")if(Array.isArray(e)){var a=e.length;for(t=0;t<a;t++)e[t]&&(n=Yo(e[t]))&&(r&&(r+=" "),r+=n)}else for(n in e)e[n]&&(r&&(r+=" "),r+=n);return r}function Wl(){for(var e,t,n=0,r="",a=arguments.length;n<a;n++)(e=arguments[n])&&(t=Yo(e))&&(r&&(r+=" "),r+=t);return r}function Jl(e){return typeof e=="object"?Wl(e):e??""}const Wo=[...` 	
\r\f \v\uFEFF`];function Zl(e,t,n){var r=e==null?"":""+e;if(n){for(var a of Object.keys(n))if(n[a])r=r?r+" "+a:a;else if(r.length)for(var o=a.length,l=0;(l=r.indexOf(a,l))>=0;){var s=l+o;(l===0||Wo.includes(r[l-1]))&&(s===r.length||Wo.includes(r[s]))?r=(l===0?"":r.substring(0,l))+r.substring(s+1):l=s}}return r===""?null:r}function Jo(e,t=!1){var n=t?" !important;":";",r="";for(var a of Object.keys(e)){var o=e[a];o!=null&&o!==""&&(r+=" "+a+": "+o+n)}return r}function oi(e){return e[0]!=="-"||e[1]!=="-"?e.toLowerCase():e}function Xl(e,t){if(t){var n="",r,a;if(Array.isArray(t)?(r=t[0],a=t[1]):r=t,e){e=String(e).replaceAll(/\/\*.*?\*\//g,"").trim();var o=!1,l=0,s=!1,f=[];r&&f.push(...Object.keys(r).map(oi)),a&&f.push(...Object.keys(a).map(oi));var u=0,h=-1;const w=e.length;for(var m=0;m<w;m++){var g=e[m];if(s?g==="/"&&e[m-1]==="*"&&(s=!1):o?o===g&&(o=!1):g==="/"&&e[m+1]==="*"?s=!0:g==='"'||g==="'"?o=g:g==="("?l++:g===")"&&l--,!s&&o===!1&&l===0){if(g===":"&&h===-1)h=m;else if(g===";"||m===w-1){if(h!==-1){var p=oi(e.substring(u,h).trim());if(!f.includes(p)){g!==";"&&m++;var b=e.substring(u,m).trim();n+=" "+b+";"}}u=m+1,h=-1}}}}return r&&(n+=Jo(r)),a&&(n+=Jo(a,!0)),n=n.trim(),n===""?null:n}return e==null?null:String(e)}function Ql(e,t,n,r,a,o){var l=e[_r];if(U||l!==n||l===void 0){var s=Zl(n,r,o);(!U||s!==e.getAttribute("class"))&&(s==null?e.removeAttribute("class"):t?e.className=s:e.setAttribute("class",s)),e[_r]=n}else if(o&&a!==o)for(var f in o){var u=!!o[f];(a==null||u!==!!a[f])&&e.classList.toggle(f,u)}return o}function si(e,t={},n,r){for(var a in n){var o=n[a];t[a]!==o&&(n[a]==null?e.style.removeProperty(a):e.style.setProperty(a,o,r))}}function ec(e,t,n,r){var a=e[er];if(U||a!==t){var o=Xl(t,r);(!U||o!==e.getAttribute("style"))&&(o==null?e.removeAttribute("style"):e.style.cssText=o),e[er]=t}else r&&(Array.isArray(r)?(si(e,n==null?void 0:n[0],r[0]),si(e,n==null?void 0:n[1],r[1],"important")):si(e,n,r));return r}function Zo(e,t){t?e.hasAttribute("selected")||e.setAttribute("selected",""):e.removeAttribute("selected")}function Xo(e,t){var n=!("__defaultValue"in e);!n&&e.__defaultValue===t||(e.__defaultValue=t,Qo(e,!n||"__value"in e))}function Qo(e,t){var n=e.__defaultValue,r=e.multiple,a=r?n??[]:null;if(!(r&&!k(a))){var o=e.selectedIndex,l=t&&r?new Set(e.selectedOptions):null;for(var s of e.options){var f=ci(s);Zo(s,r?a.includes(f):Xi(f,n))}if(t)if(l!==null)for(s of e.options){var u=l.has(s);s.selected!==u&&(s.selected=u)}else e.selectedIndex!==o&&(e.selectedIndex=o)}}function li(e,t,n=!1){if(e.multiple){if(t==null)return;if(!k(t))return rl();for(var r of e.options)r.selected=t.includes(ci(r));return}for(r of e.options){var a=ci(r);if(Xi(a,t)){r.selected=!0;return}}(!n||t!==void 0)&&(e.selectedIndex=-1)}function tc(e){var t=new MutationObserver(n=>{n.every(nc)||("__defaultValue"in e&&Qo(e,!1),"__value"in e&&li(e,e.__value))});t.observe(e,{childList:!0,subtree:!0,attributes:!0,attributeFilter:["value"]}),fa(()=>{t.disconnect()})}function ci(e){return"__value"in e?e.__value:e.value}function nc(e){if(e.target.closest("selectedcontent")!==null)return!0;if(e.type==="childList"){var t=[...e.addedNodes,...e.removedNodes];return t.length>0&&t.every(n=>n.nodeName==="SELECTEDCONTENT")}return!1}const jr=Symbol("class"),Dr=Symbol("style"),es=Symbol("is custom element"),ts=Symbol("is html"),rc=kn?"link":"LINK",ns=kn?"input":"INPUT",ac=kn?"option":"OPTION",rs=kn?"select":"SELECT",ic=kn?"progress":"PROGRESS";function ui(e){if(U){var t=!1,n=()=>{if(!t){if(t=!0,e.hasAttribute("value")){var r=e.value;Q(e,"value",null),e.value=r}if(e.hasAttribute("checked")){var a=e.checked;Q(e,"checked",null),e.checked=a}}};e[_n]=n,Kt(n),so()}}function oc(e,t){var n=fi(e);n.value===(n.value=t??void 0)||e.value===t&&(t!==0||e.nodeName!==ic)||(e.value=t??"")}function Q(e,t,n,r){var a=fi(e);U&&(a[t]=e.getAttribute(t),t==="src"||t==="srcset"||t==="href"&&e.nodeName===rc)||a[t]!==(a[t]=n)&&(t==="loading"&&(e[ra]=n),n==null?e.removeAttribute(t):typeof n!="string"&&is(e).has(t)?e[t]=n:e.setAttribute(t,n))}function sc(e,t,n,r,a=!1,o=!1){U&&a&&e.nodeName===ns&&("defaultValue"in n||"defaultChecked"in n||ui(e));var l=fi(e),s=l[es],f=!l[ts];let u=U&&s;u&&qt(!1);var h=t||{},m=e.nodeName===ac,g=e.nodeName===rs;for(var p in t)!(p in n)&&p[0]+p[1]!=="$$"&&(n[p]=null);n.class?n.class=Jl(n.class):n[jr]&&(n.class=null),n[Dr]&&(n.style??(n.style=null));var b=is(e);if(e.nodeName===ns&&"type"in n&&("value"in n||"__value"in n)){var w=n.type;(w!==h.type||w===void 0&&e.hasAttribute("type"))&&(h.type=w,Q(e,"type",w))}for(const ee in n){let I=n[ee];if(m&&ee==="value"&&I==null){e.value=e.__value="",h[ee]=I;continue}if(ee==="class"){var H=e.namespaceURI==="http://www.w3.org/1999/xhtml";Ql(e,H,I,r,t==null?void 0:t[jr],n[jr]),h[ee]=I,h[jr]=n[jr];continue}if(ee==="style"){ec(e,I,t==null?void 0:t[Dr],n[Dr]),h[ee]=I,h[Dr]=n[Dr];continue}var M=h[ee];if(!(I===M&&!(I===void 0&&e.hasAttribute(ee)))){h[ee]=I;var X=ee[0]+ee[1];if(X!=="$$")if(X==="on"){const me={},Qe="$$"+ee;let B=ee.slice(2);var Ce=Ol(B);if(Il(B)&&(B=B.slice(0,-7),me.capture=!0),!Ce&&M){if(I!=null)continue;e.removeEventListener(B,h[Qe],me),h[Qe]=null}if(Ce)ha(B,e,I),va([B]);else if(I!=null){let Ue=function(At){h[ee].call(this,At)};h[Qe]=Vo(B,e,Ue,me)}}else if(ee==="style")Q(e,ee,I);else if(ee==="autofocus")ul(e,!!I);else if(!s&&(ee==="__value"||ee==="value"&&I!=null))e.value=e.__value=I;else if(ee==="selected"&&m)Zo(e,I);else{var W=ee;f||(W=Ml(W));var Xe=W==="defaultValue"||W==="defaultChecked";if(g&&W==="defaultValue")continue;if(I==null&&!s&&!Xe)if(l[ee]=null,W==="value"||W==="checked"){let me=e;const Qe=t===void 0;if(W==="value"){let B=me.defaultValue;me.removeAttribute(W),me.defaultValue=B,me.value=me.__value=Qe?B:null}else{let B=me.defaultChecked;me.removeAttribute(W),me.defaultChecked=B,me.checked=Qe?B:!1}}else e.removeAttribute(ee);else Xe||(s||typeof I!="string")&&b.has(W)?(e[W]=I,W in l&&(l[W]=Le)):typeof I!="function"&&Q(e,W,I)}}}return u&&qt(!0),h}function ba(e,t,n=[],r=[],a=[],o,l=!1,s=!1){lo(a,n,r,f=>{var u=void 0,h={},m=e.nodeName===rs,g=!1;if(Io(()=>{var b=t(...f.map(i)),w=sc(e,u,b,o,l,s);if(g&&m){var H=e;"defaultValue"in b&&Xo(H,b.defaultValue),"value"in b&&li(H,b.value)}for(let X of Object.getOwnPropertySymbols(h))b[X]||Ge(h[X]);for(let X of Object.getOwnPropertySymbols(b)){var M=b[X];X.description===el&&(!u||M!==u[X])&&(h[X]&&Ge(h[X]),h[X]=Qt(()=>Yl(e,()=>M))),w[X]=M}u=w}),m){var p=e;Ja(()=>{var b=u;"defaultValue"in b&&Xo(p,b.defaultValue),li(p,b.value,!0),tc(p)})}g=!0})}function fi(e){return e[Qn]??(e[Qn]={[es]:e.nodeName.includes("-"),[ts]:e.namespaceURI===Gi})}var as=new Map;function is(e){var t=e.getAttribute("is")||e.nodeName,n=as.get(t);if(n)return n;as.set(t,n=new Set);for(var r,a=e,o=Element.prototype;o!==a;){r=ce(a);for(var l in r)r[l].set&&l!=="innerHTML"&&l!=="textContent"&&l!=="innerText"&&n.add(l);a=fe(a)}return n}function lc(e,t,n=t){var r=new WeakSet;fl(e,"input",async a=>{var o=a?e.defaultValue:e.value;if(o=di(e)?hi(o):o,n(o),$!==null&&r.add($),await Hn(),o!==(o=t())){var l=e.selectionStart,s=e.selectionEnd,f=e.value.length;if(e.value=o??"",s!==null){var u=e.value.length;l===s&&s===f&&u>f?(e.selectionStart=u,e.selectionEnd=u):(e.selectionStart=l,e.selectionEnd=Math.min(s,u))}}}),(U&&e.defaultValue!==e.value||Or(t)==null&&e.value)&&(n(di(e)?hi(e.value):e.value),$!==null&&r.add($)),da(()=>{var a=t();if(e===document.activeElement){var o=$;if(r.has(o))return}di(e)&&a===hi(e.value)||e.type==="date"&&!a&&!e.value||a!==e.value&&(e.value=a??"")})}function di(e){var t=e.type;return t==="number"||t==="range"}function hi(e){return e===""?null:+e}function vi(e,t){return e===t||(e==null?void 0:e[Bt])===t}function Tn(e=Oa(),t,n,r){var a=Je.r,o=F;return Ja(()=>{var l,s;return da(()=>{l=s,s=[],Or(()=>{vi(n(...s),e)||(t(e,...s),l&&vi(n(...l),e)&&t(null,...l))})}),()=>{let f=o;for(;f!==a&&f.parent!==null&&f.parent.f&Zn;)f=f.parent;const u=()=>{s&&vi(n(...s),e)&&t(null,...s)},h=f.teardown;f.teardown=()=>{u(),h==null||h()}}}),e}const cc={get(e,t){if(!e.exclude.has(t))return e.props[t]},set(e,t){return!1},getOwnPropertyDescriptor(e,t){if(!e.exclude.has(t)&&t in e.props)return{enumerable:!0,configurable:!0,value:e.props[t]}},has(e,t){return e.exclude.has(t)?!1:t in e.props},ownKeys(e){return Reflect.ownKeys(e.props).filter(t=>!e.exclude.has(t))}};function wa(e,t,n){return new Proxy({props:e,exclude:t},cc)}function _e(e,t,n,r){var a=r,o=!0,l=()=>(o&&(o=!1,a=r),a),s;s=e[t],s===void 0&&r!==void 0&&(s=l());var f;f=()=>{var g=e[t];return g===void 0?l():(o=!0,g)};var u=!1,h=Va(()=>(u=!1,f())),m=F;return(function(g,p){if(arguments.length>0){const b=p?i(h):g;return C(h,b),u=!0,a!==void 0&&(a=b),g}return hn&&u||(m.f&We)!==0?h.v:i(h)})}function uc(e){return new fc(e)}class fc{constructor(t){j(this,bn);j(this,Ct);var o;var n=new Map,r=(l,s)=>{var f=wo(s,!1,!1);return n.set(l,f),f};const a=new Proxy({...t.props||{},$$events:{}},{get(l,s){return i(n.get(s)??r(s,Reflect.get(l,s)))},has(l,s){return s===Xn?!0:(i(n.get(s)??r(s,Reflect.get(l,s))),Reflect.has(l,s))},set(l,s,f){return C(n.get(s)??r(s,f),f),Reflect.set(l,s,f)}});L(this,Ct,(t.hydrate?Vl:Ko)(t.component,{target:t.target,anchor:t.anchor,props:a,context:t.context,intro:t.intro??!1,recover:t.recover,transformError:t.transformError})),(!((o=t==null?void 0:t.props)!=null&&o.$$host)||t.sync===!1)&&he(),L(this,bn,a.$$events);for(const l of Object.keys(d(this,Ct)))l==="$set"||l==="$destroy"||l==="$on"||T(this,l,{get(){return d(this,Ct)[l]},set(s){d(this,Ct)[l]=s},enumerable:!0});d(this,Ct).$set=l=>{Object.assign(a,l)},d(this,Ct).$destroy=()=>{zl(d(this,Ct))}}$set(t){d(this,Ct).$set(t)}$on(t,n){d(this,bn)[t]=d(this,bn)[t]||[];const r=(...a)=>n.call(this,...a);return d(this,bn)[t].push(r),()=>{d(this,bn)[t]=d(this,bn)[t].filter(a=>a!==r)}}$destroy(){d(this,Ct).$destroy()}}bn=new WeakMap,Ct=new WeakMap;let os=class{};typeof HTMLElement=="function"&&(os=class extends HTMLElement{constructor(t,n,r){super();N(this,"$$ctor");N(this,"$$s");N(this,"$$c");N(this,"$$cn",!1);N(this,"$$d",{});N(this,"$$r",!1);N(this,"$$p_d",{});N(this,"$$l",{});N(this,"$$l_u",new Map);N(this,"$$me");N(this,"$$shadowRoot",null);this.$$ctor=t,this.$$s=n,r&&(this.$$shadowRoot=this.attachShadow(r))}addEventListener(t,n,r){if(this.$$l[t]=this.$$l[t]||[],this.$$l[t].push(n),this.$$c){const a=this.$$c.$on(t,n);this.$$l_u.set(n,a)}super.addEventListener(t,n,r)}removeEventListener(t,n,r){if(super.removeEventListener(t,n,r),this.$$c){const a=this.$$l_u.get(n);a&&(a(),this.$$l_u.delete(n))}}async connectedCallback(){if(this.$$cn=!0,!this.$$c){let t=function(a){return o=>{const l=Ua("slot");a!=="default"&&(l.name=a),Y(o,l)}};if(await Promise.resolve(),!this.$$cn||this.$$c)return;const n={},r=dc(this);for(const a of this.$$s)a in r&&(a==="default"&&!this.$$d.children?(this.$$d.children=t(a),n.default=!0):n[a]=t(a));for(const a of this.attributes){const o=this.$$g_p(a.name);o in this.$$d||(this.$$d[o]=ya(o,a.value,this.$$p_d,"toProp"))}for(const a in this.$$p_d)!(a in this.$$d)&&this[a]!==void 0&&(this.$$d[a]=this[a],delete this[a]);this.$$c=uc({component:this.$$ctor,target:this.$$shadowRoot||this,props:{...this.$$d,$$slots:n,$$host:this}}),this.$$me=kl(()=>{da(()=>{var a;this.$$r=!0;for(const o of Ne(this.$$c)){if(!((a=this.$$p_d[o])!=null&&a.reflect))continue;this.$$d[o]=this.$$c[o];const l=ya(o,this.$$d[o],this.$$p_d,"toAttribute");l==null?this.removeAttribute(this.$$p_d[o].attribute||o):this.setAttribute(this.$$p_d[o].attribute||o,l)}this.$$r=!1})});for(const a in this.$$l)for(const o of this.$$l[a]){const l=this.$$c.$on(a,o);this.$$l_u.set(o,l)}this.$$l={}}}attributeChangedCallback(t,n,r){var a;this.$$r||(t=this.$$g_p(t),this.$$d[t]=ya(t,r,this.$$p_d,"toProp"),(a=this.$$c)==null||a.$set({[t]:this.$$d[t]}))}disconnectedCallback(){this.$$cn=!1,Promise.resolve().then(()=>{!this.$$cn&&this.$$c&&(this.$$c.$destroy(),this.$$me(),this.$$c=void 0)})}$$g_p(t){return Ne(this.$$p_d).find(n=>this.$$p_d[n].attribute===t||!this.$$p_d[n].attribute&&n.toLowerCase()===t)||t}});function ya(e,t,n,r){var o;const a=(o=n[e])==null?void 0:o.type;if(t=a==="Boolean"&&typeof t!="boolean"?t!=null:t,!r||!n[e])return t;if(r==="toAttribute")switch(a){case"Object":case"Array":return t==null?null:JSON.stringify(t);case"Boolean":return t?"":null;case"Number":return t??null;default:return t}else switch(a){case"Object":case"Array":return t&&JSON.parse(t);case"Boolean":return t;case"Number":return t!=null?+t:t;default:return t}}function dc(e){const t={};return e.childNodes.forEach(n=>{t[n.slot||"default"]=!0}),t}function $n(e,t,n,r,a,o){let l=class extends os{constructor(){super(e,n,a),this.$$p_d=t}static get observedAttributes(){return Ne(t).map(s=>(t[s].attribute||s).toLowerCase())}};return Ne(t).forEach(s=>{T(l.prototype,s,{get(){return this.$$c&&s in this.$$c?this.$$c[s]:this.$$d[s]},set(f){var m;f=ya(s,f,t),this.$$d[s]=f;var u=this.$$c;if(u){var h=(m=ge(u,s))==null?void 0:m.get;h?u[s]=f:u.$set({[s]:f})}}})}),r.forEach(s=>{T(l.prototype,s,{get(){var f;return(f=this.$$c)==null?void 0:f[s]}})}),e.element=l,l}var hc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),vc=Se('<div class="altcha-checkbox"><input/> <svg aria-hidden="true" width="12" height="9" viewBox="0 0 12 9"><polyline points="1 5 4 8 11 1"></polyline></svg> <div class="altcha-spinner altcha-checkbox-spinner" aria-hidden="true"></div></div>');function ss(e,t){un(t,!0);let n=_e(t,"loading"),r=wa(t,hc),a;function o(){a==null||a.click()}var l={get loading(){return n()},set loading(h){n(h),he()}},s=vc(),f=He(s);ba(f,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),Tn(f,h=>a=h,()=>a);var u=ye(f,2);return Na(2),Oe(s),Ze(()=>Q(s,"data-loading",n())),ha("click",u,o),Y(e,s),fn(l)}va(["click"]),$n(ss,{loading:{}},[],[],{mode:"open"});var pc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),gc=Se('<div class="altcha-checkbox-native"><input/> <div class="altcha-spinner altcha-checkbox-native-spinner"></div></div>');function ls(e,t){un(t,!0);let n=_e(t,"loading"),r=wa(t,pc);var a={get loading(){return n()},set loading(s){n(s),he()}},o=gc(),l=He(o);return ba(l,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),Na(2),Oe(o),Ze(()=>Q(o,"data-loading",n())),Y(e,o),fn(a)}$n(ls,{loading:{}},[],[],{mode:"open"});var mc=Se('<div><a target="_blank" rel="noopener" class="altcha-logo" aria-hidden="true" tabindex="-1"><svg width="22" height="22" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M2.33955 16.4279C5.88954 20.6586 12.1971 21.2105 16.4279 17.6604C18.4699 15.947 19.6548 13.5911 19.9352 11.1365L17.9886 10.4279C17.8738 12.5624 16.909 14.6459 15.1423 16.1284C11.7577 18.9684 6.71167 18.5269 3.87164 15.1423C1.03163 11.7577 1.4731 6.71166 4.8577 3.87164C8.24231 1.03162 13.2883 1.4731 16.1284 4.8577C16.9767 5.86872 17.5322 7.02798 17.804 8.2324L19.9522 9.01429C19.7622 7.07737 19.0059 5.17558 17.6604 3.57212C14.1104 -0.658624 7.80283 -1.21043 3.57212 2.33956C-0.658625 5.88958 -1.21046 12.1971 2.33955 16.4279Z" fill="currentColor"></path><path d="M3.57212 2.33956C1.65755 3.94607 0.496389 6.11731 0.12782 8.40523L2.04639 9.13961C2.26047 7.15832 3.21057 5.25375 4.8577 3.87164C8.24231 1.03162 13.2883 1.4731 16.1284 4.8577L13.8302 6.78606L19.9633 9.13364C19.7929 7.15555 19.0335 5.20847 17.6604 3.57212C14.1104 -0.658624 7.80283 -1.21043 3.57212 2.33956Z" fill="currentColor"></path><path d="M7 10H5C5 12.7614 7.23858 15 10 15C12.7614 15 15 12.7614 15 10H13C13 11.6569 11.6569 13 10 13C8.3431 13 7 11.6569 7 10Z" fill="currentColor"></path></svg></a></div>');function pi(e,t){un(t,!0);let n=_e(t,"strings");const r="https://altcha.org";var a={get strings(){return n()},set strings(s){n(s),he()}},o=mc(),l=He(o);return Q(l,"href",r),Oe(o),Ze(()=>Q(l,"aria-label",n().ariaLinkLabel)),Y(e,o),fn(a)}$n(pi,{strings:{}},[],[],{mode:"open"});var bc=Se('<div class="altcha-footer"><p></p> <!></div>');function gi(e,t){un(t,!0);let n=_e(t,"logo"),r=_e(t,"strings");var a={get logo(){return n()},set logo(u){n(u),he()},get strings(){return r()},set strings(u){r(u),he()}},o=bc(),l=He(o);Go(l,()=>r().footer,!0),Oe(l);var s=ye(l,2);{var f=u=>{pi(u,{get strings(){return r()}})};De(s,u=>{n()&&u(f)})}return Oe(o),Y(e,o),fn(a)}$n(gi,{logo:{},strings:{}},[],[],{mode:"open"});var wc=new Set(["$$slots","$$events","$$legacy","$$host","loading"]),yc=Se('<div class="altcha-switch"><input/>  <div class="altcha-switch-toggle"><div class="altcha-spinner altcha-switch-spinner"></div></div></div>');function cs(e,t){un(t,!0);let n=_e(t,"loading"),r=wa(t,wc),a;function o(){a==null||a.click()}var l={get loading(){return n()},set loading(h){n(h),he()}},s=yc(),f=He(s);ba(f,()=>({type:"checkbox",...r}),void 0,void 0,void 0,void 0,!0),Tn(f,h=>a=h,()=>a);var u=ye(f,2);return Oe(s),Ze(()=>Q(s,"data-loading",n())),ha("click",u,o),Y(e,s),fn(l)}va(["click"]),$n(cs,{loading:{}},[],[],{mode:"open"});var Ye=(e=>(e.ERROR="error",e.LOADING="loading",e.PLAYING="playing",e.PAUSED="paused",e.READY="ready",e))(Ye||{}),us=(e=>(e.SHA_256="SHA-256",e.SHA_384="SHA-384",e.SHA_512="SHA-512",e))(us||{}),te=(e=>(e.CODE="code",e.ERROR="error",e.VERIFIED="verified",e.VERIFYING="verifying",e.UNVERIFIED="unverified",e.EXPIRED="expired",e))(te||{}),_c=Se('<div class="altcha-code-challenge-title"> </div>'),xc=Se('<div class="altcha-spinner"></div>'),kc=ri('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M12.8659 3.00017L22.3922 19.5002C22.6684 19.9785 22.5045 20.5901 22.0262 20.8662C21.8742 20.954 21.7017 21.0002 21.5262 21.0002H2.47363C1.92135 21.0002 1.47363 20.5525 1.47363 20.0002C1.47363 19.8246 1.51984 19.6522 1.60761 19.5002L11.1339 3.00017C11.41 2.52187 12.0216 2.358 12.4999 2.63414C12.6519 2.72191 12.7782 2.84815 12.8659 3.00017ZM10.9999 16.0002V18.0002H12.9999V16.0002H10.9999ZM10.9999 9.00017V14.0002H12.9999V9.00017H10.9999Z"></path></svg>'),Ec=ri('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M15 7C15 6.44772 15.4477 6 16 6C16.5523 6 17 6.44772 17 7V17C17 17.5523 16.5523 18 16 18C15.4477 18 15 17.5523 15 17V7ZM7 7C7 6.44772 7.44772 6 8 6C8.55228 6 9 6.44772 9 7V17C9 17.5523 8.55228 18 8 18C7.44772 18 7 17.5523 7 17V7Z"></path></svg>'),Sc=ri('<svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M4 12H7C8.10457 12 9 12.8954 9 14V19C9 20.1046 8.10457 21 7 21H4C2.89543 21 2 20.1046 2 19V12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12V19C22 20.1046 21.1046 21 20 21H17C15.8954 21 15 20.1046 15 19V14C15 12.8954 15.8954 12 17 12H20C20 7.58172 16.4183 4 12 4C7.58172 4 4 7.58172 4 12Z"></path></svg>'),Cc=Se('<button type="button" class="altcha-button altcha-button-secondary"><!></button>'),Ac=Se('<audio hidden="" autoplay=""></audio>'),Tc=Se('<div class="altcha-code-challenge"><form data-code-challenge="true"><!> <div class="altcha-code-challenge-text"> </div> <img class="altcha-code-challenge-image" alt=""/> <div class="altcha-code-challenge-row"><input type="text" class="altcha-input" autocomplete="off" name="" required=""/> <!> <button type="button" class="altcha-button altcha-button-secondary"><svg aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M2 12C2 17.5228 6.47715 22 12 22C17.5228 22 22 17.5228 22 12C22 6.47715 17.5228 2 12 2V4C16.4183 4 20 7.58172 20 12C20 16.4183 16.4183 20 12 20C7.58172 20 4 16.4183 4 12C4 9.25022 5.38734 6.82447 7.50024 5.38451L7.5 8H9.5V2L3.5 2V4L5.99918 3.99989C3.57075 5.82434 2 8.72873 2 12Z"></path></svg></button></div> <div class="altcha-code-challenge-buttons"><button type="submit" class="altcha-button"> </button> <button type="button" class="altcha-button altcha-button-secondary"> </button></div></form> <!></div>');function fs(e,t){un(t,!0);let n=_e(t,"audioUrl"),r=_e(t,"codeChallenge"),a=_e(t,"config"),o=_e(t,"imageUrl"),l=_e(t,"onCancel"),s=_e(t,"onReload"),f=_e(t,"onSubmit"),u=_e(t,"strings"),h=G(void 0),m=G(void 0),g=G(void 0),p=G(!1),b=G(""),w=G(!1);ii(()=>(a().disableAutoFocus||Hn().then(()=>{var S;(S=i(g))==null||S.focus()}),()=>{i(m)&&(i(m).pause(),C(m,void 0))}));function H(){C(h,Ye.PAUSED,!0)}function M(S){C(h,Ye.ERROR,!0)}function X(){C(h,Ye.READY,!0)}function Ce(){C(h,Ye.LOADING,!0)}function W(){C(h,Ye.PLAYING,!0)}function Xe(){C(h,Ye.PAUSED,!0)}function ee(S){var ne;S.code==="Space"?(S.preventDefault(),S.stopPropagation(),Qe()):S.code==="Escape"&&(S.preventDefault(),S.stopPropagation(),(ne=l())==null||ne())}function I(S){var ne;S.preventDefault(),S.stopPropagation(),(ne=f())==null||ne(i(b))}function me(S){S.play().catch(ne=>{if(!(ne instanceof DOMException&&ne.name==="AbortError"))throw ne})}function Qe(){i(m)?i(h)===Ye.LOADING||(i(m).paused?(n()&&i(m).src!==n()&&(i(m).src=n()),i(m).currentTime=0,me(i(m))):i(m).pause()):(C(w,!0),requestAnimationFrame(()=>{i(m)&&n()&&(i(m).src=n(),me(i(m)))}))}var B={get audioUrl(){return n()},set audioUrl(S){n(S),he()},get codeChallenge(){return r()},set codeChallenge(S){r(S),he()},get config(){return a()},set config(S){a(S),he()},get imageUrl(){return o()},set imageUrl(S){o(S),he()},get onCancel(){return l()},set onCancel(S){l(S),he()},get onReload(){return s()},set onReload(S){s(S),he()},get onSubmit(){return f()},set onSubmit(S){f(S),he()},get strings(){return u()},set strings(S){u(S),he()}},Ue=Tc(),At=He(Ue),dt=He(At);{var Tt=S=>{var ne=_c(),Wn=ar(ne,!0);Ze(()=>en(Wn,u().verificationRequired)),Y(S,ne)};De(dt,S=>{a().codeChallengeDisplay!=="standard"&&S(Tt)})}var xe=ye(dt,2),wn=ar(xe,!0),A=ye(xe,2),Ve=ye(A,2),ve=He(Ve);ui(ve),ve.disabled=i(p),Tn(ve,S=>C(g,S),()=>i(g));var _=ye(ve,2);{var Br=S=>{var ne=Cc(),Wn=He(ne);{var Wr=it=>{var an=xc();Y(it,an)},_i=it=>{var an=kc();Y(it,an)},xi=it=>{var an=Ec();Y(it,an)},ki=it=>{var an=Sc();Y(it,an)};De(Wn,it=>{i(h)===Ye.LOADING?it(Wr):i(h)===Ye.ERROR?it(_i,1):i(h)===Ye.PLAYING?it(xi,2):it(ki,-1)})}Oe(ne),Ze(()=>{Q(ne,"title",u().getAudioChallenge),ne.disabled=i(h)===Ye.LOADING||i(h)===Ye.ERROR,Q(ne,"aria-label",i(h)===Ye.LOADING?u().loading:u().getAudioChallenge)}),je("click",ne,()=>Qe(),!0),Y(S,ne)};De(_,S=>{r().audio&&S(Br)})}var Kr=ye(_,2);Oe(Ve);var rn=ye(Ve,2),qr=He(rn),Ea=ar(qr,!0),Yn=ye(qr,2),Gr=ar(Yn,!0);Oe(rn),Oe(At);var Yr=ye(At,2);{var ht=S=>{var ne=Ac();Tn(ne,Wn=>C(m,Wn),()=>i(m)),je("error",ne,M),je("loadstart",ne,Ce),je("canplay",ne,X),je("pause",ne,Xe),je("playing",ne,W),je("ended",ne,H),Y(S,ne)};De(Yr,S=>{i(w)&&S(ht)})}return Oe(Ue),Ze(()=>{en(wn,u().enterCodeFromImage),Q(A,"src",o()),Q(ve,"minlength",r().length||1),Q(ve,"maxlength",r().length),Q(ve,"placeholder",u().enterCode),Q(ve,"aria-label",i(h)===Ye.LOADING?u().loading:i(h)===Ye.PLAYING?"":u().enterCodeAria),Q(ve,"aria-live",i(h)?"assertive":"polite"),Q(ve,"aria-busy",i(h)===Ye.LOADING),Q(Kr,"title",u().reload),Q(Kr,"aria-label",u().reload),Q(qr,"aria-label",u().verify),en(Ea,u().verify),Q(Yn,"aria-label",u().cancel),en(Gr,u().cancel)}),je("submit",At,I,!0),ha("keydown",ve,ee),lc(ve,()=>i(b),S=>C(b,S)),je("click",Kr,()=>{var S;return(S=s())==null?void 0:S()},!0),je("click",Yn,()=>{var S;return(S=l())==null?void 0:S()},!0),Y(e,Ue),fn(B)}va(["keydown"]),$n(fs,{audioUrl:{},codeChallenge:{},config:{},imageUrl:{},onCancel:{},onReload:{},onSubmit:{},strings:{}},[],[],{mode:"open"});var $c=new Set(["$$slots","$$events","$$legacy","$$host","anchor","children","display","backdrop","onClickOutside","onClickOutsideDelay","onClose","placement","updateUISignal","variant"]),Rc=Se('<div class="altcha-popover-backdrop" data-backdrop=""></div>'),Pc=Se('<div class="altcha-popover-arrow"></div>'),Ic=Se('<div role="button" class="altcha-popover-close">&times;</div>'),Lc=Se('<!> <div><!> <!> <div class="altcha-popover-content"><!></div></div>',1);function mi(e,t){un(t,!0);let n=_e(t,"anchor"),r=_e(t,"children"),a=_e(t,"display",7,"standard"),o=_e(t,"backdrop",7,!1),l=_e(t,"onClickOutside"),s=_e(t,"onClickOutsideDelay",7,600),f=_e(t,"onClose"),u=_e(t,"placement",7,"auto"),h=_e(t,"updateUISignal"),m=_e(t,"variant",7,"neutral"),g=wa(t,$c),p=G(void 0),b=G(void 0),w=G(!1),H=G(0);ut(()=>{u()!=="auto"&&C(w,u()==="top")}),ut(()=>{h()&&Xe()}),ii(()=>{const A=a()==="bottomsheet"||a()==="overlay";return A&&(i(b)&&document.body.append(i(b)),i(p)&&document.body.append(i(p))),Xe(),Hn().then(()=>{C(H,Date.now(),!0)}),()=>{A&&(i(b)&&document.body.removeChild(i(b)),i(p)&&document.body.removeChild(i(p)))}});function M(){var A;(A=f())==null||A()}function X(A){var ve,_;const Ve=A.target;!((ve=i(p))!=null&&ve.contains(Ve))&&(!s()||i(H)+s()<Date.now())&&((_=l())==null||_())}function Ce(){Xe()}function W(){Xe()}function Xe(){if(n()&&u()==="auto"&&i(p)){const A=n().getBoundingClientRect(),ve=document.documentElement.clientHeight-(A.top+A.height)<i(p).clientHeight;i(w)!==ve&&C(w,ve)}}var ee={get anchor(){return n()},set anchor(A){n(A),he()},get children(){return r()},set children(A){r(A),he()},get display(){return a()},set display(A="standard"){a(A),he()},get backdrop(){return o()},set backdrop(A=!1){o(A),he()},get onClickOutside(){return l()},set onClickOutside(A){l(A),he()},get onClickOutsideDelay(){return s()},set onClickOutsideDelay(A=600){s(A),he()},get onClose(){return f()},set onClose(A){f(A),he()},get placement(){return u()},set placement(A="auto"){u(A),he()},get updateUISignal(){return h()},set updateUISignal(A){h(A),he()},get variant(){return m()},set variant(A="neutral"){m(A),he()}},I=Lc();je("click",Dn,X,!0),je("resize",Dn,Ce),je("scroll",Dn,W);var me=rr(I);{var Qe=A=>{var Ve=Rc();Tn(Ve,ve=>C(b,ve),()=>i(b)),Y(A,Ve)};De(me,A=>{o()&&A(Qe)})}var B=ye(me,2);ba(B,()=>({...g,class:`altcha-popover ${(t.class||"")??""}`,"data-popover":!0,"data-variant":m(),"data-top":i(w),"data-display":a()}));var Ue=He(B);{var At=A=>{var Ve=Pc();Y(A,Ve)};De(Ue,A=>{a()==="standard"&&A(At)})}var dt=ye(Ue,2);{var Tt=A=>{var Ve=Ic();je("click",Ve,M,!0),Y(A,Ve)};De(dt,A=>{a()!=="standard"&&A(Tt)})}var xe=ye(dt,2),wn=He(xe);return Bl(wn,()=>r()??Re),Oe(xe),Oe(B),Tn(B,A=>C(p,A),()=>i(p)),Y(e,I),fn(ee)}$n(mi,{anchor:{},children:{},display:{},backdrop:{},onClickOutside:{},onClickOutsideDelay:{},onClose:{},placement:{},updateUISignal:{},variant:{}},[],[],{mode:"open"});function Oc(e){return Array.from(new Uint8Array(e)).map(t=>t.toString(16).padStart(2,"0")).join("")}function Nc(e,t="altcha-css",n){var r,a;if(typeof document<"u"&&document&&!document.getElementById(t)){const o=document.createElement("style");o.id=t,o.textContent=e;const l=((r=document.currentScript)==null?void 0:r.nonce)??((a=document.querySelector('meta[name="csp-nonce"]'))==null?void 0:a.content);l&&(o.nonce=l),document.head.appendChild(o)}}Object.values(us);async function ds(e){var g;const{challenge:t,concurrency:n=navigator.hardwareConcurrency,controller:r=new AbortController,createWorker:a,onOutOfMemory:o=p=>p>1?Math.floor(p/2):0,counterMode:l,timeout:s}=e,f=Math.min(16,Math.max(1,n)),u=[],h=()=>{for(const p of u)p.terminate()};for(let p=0;p<f;p++)u.push(await a(t.parameters.algorithm));let m=null;try{m=await Promise.race(u.map((p,b)=>(r.signal.addEventListener("abort",()=>{p.postMessage({type:"abort"})}),new Promise((w,H)=>{p.addEventListener("error",M=>{H(M)}),p.addEventListener("message",M=>{if(M.data){for(const X of u)X!==p&&X.postMessage({type:"abort"});if(M.data.error)return H(new Error(M.data.error))}w(M.data)}),p.postMessage({challenge:t,counterMode:l,counterStart:b,counterStep:f,timeout:s,type:"work"})}))))}catch(p){if(p instanceof Error&&!!((g=p==null?void 0:p.message)!=null&&g.includes("Out of memory"))&&o){h();const w=o(f);if(w)return ds({...e,challenge:t,controller:r,concurrency:w,createWorker:a})}throw p}finally{h()}return r.signal.aborted?null:m||null}class Mc{constructor(t={}){N(this,"TAG_CODES",{INPUT:1,TEXTAREA:2,SELECT:3,BUTTON:4,A:5,DETAILS:6,SUMMARY:7,IFRAME:8,VIDEO:9,AUDIO:10});N(this,"maxSamples");N(this,"sampleInterval");N(this,"target");N(this,"focusStartTime",0);N(this,"focusInteraction",0);N(this,"focusInteractionTimer",null);N(this,"lastPointerSample",0);N(this,"lastTouchSample",0);N(this,"lastScrollSample",0);N(this,"pendingPointer",null);N(this,"pendingTouch",null);N(this,"focus",[]);N(this,"pointer",[]);N(this,"scroll",[]);N(this,"touch",[]);N(this,"onFocus",t=>{if(this.focusInteraction===2)return;const n=t.target;if(!(n instanceof Element))return;const r=performance.now();this.focusStartTime===0&&(this.focusStartTime=r),this.focus.push([Math.round(r-this.focusStartTime),n.tabIndex,this.TAG_CODES[n.tagName]??0,this.focusInteraction?1:0]),this.evict(this.focus)});N(this,"onInteraction",t=>{this.focusInteraction="keyCode"in t?1:2,this.focusInteractionTimer&&clearTimeout(this.focusInteractionTimer),this.focusInteractionTimer=setTimeout(()=>{this.focusInteraction=0},100)});N(this,"onPointer",t=>{if(t.pointerType==="touch")return;const n=t.timeStamp||performance.now();this.pendingPointer=[Math.round(t.clientX),Math.round(t.clientY),Math.round(n)],n-this.lastPointerSample>=this.sampleInterval&&(this.pointer.push(this.pendingPointer),this.lastPointerSample=n,this.pendingPointer=null,this.evict(this.pointer))});N(this,"onScroll",()=>{const t=performance.now();t-this.lastScrollSample<this.sampleInterval||(this.scroll.push([Math.round(window.scrollY),Math.round(t)]),this.lastScrollSample=t,this.evict(this.scroll))});N(this,"onTouchMove",t=>{const n=t.timeStamp||performance.now(),r=t.touches[0];r&&(this.pendingTouch=[Math.round(r.clientX),Math.round(r.clientY),Math.round(n),Math.round(r.force*1e3)/1e3,Math.round(r.radiusX||0),Math.round(r.radiusY||0)],n-this.lastTouchSample>=this.sampleInterval&&(this.touch.push(this.pendingTouch),this.lastTouchSample=n,this.pendingTouch=null,this.evict(this.touch)))});const{maxSamples:n=60,sampleInterval:r=50,target:a=window}=t;this.maxSamples=n,this.sampleInterval=r,this.target=a,this.attach()}destroy(){const t={capture:!0};this.target.removeEventListener("focusin",this.onFocus,t),this.target.removeEventListener("keydown",this.onInteraction,t),this.target.removeEventListener("pointerdown",this.onInteraction,t),this.target.removeEventListener("pointermove",this.onPointer,t),this.target.removeEventListener("scroll",this.onScroll,t),this.target.removeEventListener("touchmove",this.onTouchMove,t)}export(){return{focus:this.focus,maxTouchPoints:navigator.maxTouchPoints||0,pointer:this.pointer,scroll:this.scroll,time:Date.now(),touch:this.touch}}attach(){const t={passive:!0,capture:!0};this.target.addEventListener("focusin",this.onFocus,t),this.target.addEventListener("keydown",this.onInteraction,t),this.target.addEventListener("pointerdown",this.onInteraction,t),this.target.addEventListener("pointermove",this.onPointer,t),this.target.addEventListener("scroll",this.onScroll,t),this.target.addEventListener("touchmove",this.onTouchMove,t)}evict(t){t.length>this.maxSamples&&t.splice(0,t.length-this.maxSamples)}}var jc=Se('<div class="altcha-overlay-backdrop" data-backdrop=""></div>'),Dc=Se('<div class="altcha-overlay-content"></div>'),Uc=Se('<div role="button" class="altcha-overlay-close">&times;</div> <!>',1),Fc=Se('<div class="altcha-floating-arrow"></div>'),Hc=Se('<input type="hidden"/>'),Vc=Se('<div class="altcha-error">Secure context (HTTPS) required.</div>'),hs=Se('<div class="altcha-error"> </div>'),zc=Se("<!> <!>",1),Bc=Se('<!> <div class="altcha"><!> <div class="altcha-main"><div><div class="altcha-checkbox-wrap"><!> <label><!></label></div> <!></div> <!> <!> <!></div> <!></div>',1);function Kc(e,t){un(t,!0);const n=()=>io(h,"$altchaDefaults",a),r=()=>io(b,"$altchaI18nStore",a),[a,o]=cl(),l='input[type="text"]:not([data-no-spamfilter]), textarea:not([data-no-spamfilter])',s='input[type="submit"], button[type="submit"], button:not([type="button"]):not([type="reset"])',f=["ar","fa","he","ur"],{isSecureContext:u}=globalThis,{store:h}=globalThis.$altcha.defaults,m=navigator.hardwareConcurrency||2,g=navigator.deviceMemory||0,p=g&&g<=4?Math.min(4,m):m,b=globalThis.$altcha.i18n.store,w=t.$$host,H=(c,v)=>{Hn().then(()=>{w==null||w.dispatchEvent(new CustomEvent(c,{detail:v}))})};let M=null,X=G(dn(new URL(location.origin))),Ce=G(!1),W=G(null),Xe=G(null),ee=G(null),I=G(dn(te.UNVERIFIED)),me=G(void 0),Qe=G(void 0),B=G(null),Ue=G(void 0),At=G(null),dt=G(null),Tt=G(null),xe=G(null),wn=G(dn([])),A=G(0),Ve=G(dn({})),ve=G(!0);const _=nt(()=>({fetch:(c,v)=>fetch(c,v),audioChallengeLanguage:"",auto:"off",barPlacement:"bottom",challenge:"",codeChallenge:null,codeChallengeDisplay:"standard",credentials:null,debug:!1,disableAutoFocus:!1,display:"standard",floatingAnchor:"",floatingOffset:8,floatingPersist:!1,floatingPlacement:"auto",hideFooter:!1,hideLogo:!1,humanInteractionSignature:!0,language:"",mockError:!1,minDuration:500,overlayContent:"",name:"altcha",popoverPlacement:"auto",retryOnOutOfMemoryError:!0,setCookie:null,serverVerificationFields:!1,serverVerificationTimeZone:!1,test:!1,timeout:9e4,type:"checkbox",validationMessage:"",verifyFunction:null,verifyUrl:"",workers:p,...n(),...i(Ve)})),Br=nt(()=>`altcha-checkbox-${t.id||Math.floor(Math.random()*1e12).toString(16)}`),Kr=nt(()=>Yc(i(_).type)),rn=nt(()=>i(_).auto),qr=nt(()=>i(I)===te.VERIFYING),Ea=nt(()=>!i(_).hideFooter),Yn=nt(()=>!i(_).hideLogo&&i(_).display!=="bar"),Gr=nt(()=>Wc(r(),[i(_).language,document.documentElement.lang,...navigator.languages])),Yr=nt(()=>f.includes(i(Gr).language)?"rtl":void 0),ht=nt(()=>({...i(Gr).strings})),S=nt(()=>{var c,v,x;return(v=(c=i(W))==null?void 0:c.audio)!=null&&v.match(/^(https?:)?\//)?Sa(i(W).audio,i(X),{language:i(_).audioChallengeLanguage||i(Gr).language}).toString():(x=i(W))==null?void 0:x.audio}),ne=nt(()=>{var c,v,x;return(v=(c=i(W))==null?void 0:c.image)!=null&&v.match(/^(https?:)?\//)?Sa(i(W).image,i(X)):(x=i(W))==null?void 0:x.image});ut(()=>{Jr({auto:t.auto,challenge:t.challenge,display:t.display,language:t.language,name:t.name,type:t.type,workers:t.workers})}),ut(()=>{t.theme?w==null||w.setAttribute("theme",t.theme):w==null||w.removeAttribute("theme")}),ut(()=>{if(t.configuration)try{Jr(JSON.parse(t.configuration))}catch{pe("unable to parse the `configuration` attribute (JSON expected)")}}),ut(()=>{i(ee)!==i(_).display&&Ca(i(_).display)}),ut(()=>{i(Ce)&&i(I)===te.VERIFYING&&C(Ce,!1)}),ut(()=>{!i(Ce)&&i(I)===te.VERIFIED&&C(Ce,!0)}),ut(()=>{if(!i(Ce)){const c=Ei();c&&c.checked&&(c.checked=!1)}}),ut(()=>{var c;i(I)===te.VERIFIED&&((c=Ei())==null||c.setCustomValidity(""))}),ut(()=>{if(i(rn)==="onload"){const c=setTimeout(()=>{mr()},10);return()=>{c&&clearTimeout(c)}}}),ut(()=>{i(dt)&&pe("error:",i(dt))}),ut(()=>{i(xe)&&i(_).setCookie&&uu(i(xe),i(_).setCookie)}),ii(()=>{var c,v;return pe("mounted","3.5.0"),w&&globalThis.$altcha.instances.add(w),C(B,Zc(),!0),(c=i(B))==null||c.addEventListener("reset",ks),(v=i(B))==null||v.addEventListener("submit",Es,{capture:!0}),document.addEventListener("focusin",xs),Wn(),i(_).humanInteractionSignature&&(pe("human interaction signature enabled"),M=new Mc),H("load"),u||pe("secure context (HTTPS) required"),()=>{var x,y;_i(),w&&globalThis.$altcha.instances.delete(w),i(Tt)&&clearTimeout(i(Tt)),(x=i(B))==null||x.removeEventListener("reset",ks),(y=i(B))==null||y.removeEventListener("submit",Es,{capture:!0}),document.removeEventListener("focusin",xs),M==null||M.destroy()}});function Wn(){C(wn,[...globalThis.$altcha.plugins].map(c=>new c(w)),!0),pe("activating plugins",i(wn).map(c=>c.constructor.name));for(const c of i(wn))c.activate()}async function Wr(c,...v){let x;for(const y of i(wn))x=await y[c].call(y,...v);return x}function _i(){for(const c of i(wn))c.destroy()}function xi(c){const[v,x]=c.salt.split("?"),y={};if(x)try{Object.assign(y,Object.fromEntries(new URLSearchParams(x).entries()))}catch{}const D={codeChallenge:c.codeChallenge,parameters:{algorithm:c.algorithm,cost:1,data:y,expiresAt:y!=null&&y.expires?parseInt(y.expires,10):void 0,keyLength:c.algorithm==="SHA-512"?64:c.algorithm==="SHA-384"?48:32,nonce:Oc(new TextEncoder().encode(c.salt)),keyPrefix:c.challenge,salt:""},signature:c.signature};return Object.defineProperties(D,{_originalSalt:{enumerable:!1,value:c.salt,writable:!1},_version:{enumerable:!1,value:1,writable:!1}}),D}function ki(c,v){return{algorithm:c.parameters.algorithm,challenge:c.parameters.keyPrefix,number:v.counter,salt:"_originalSalt"in c?c._originalSalt:c.parameters.nonce,signature:c.signature,took:v.time||0}}async function it(c){await new Promise(v=>setTimeout(v,c))}async function an(c=i(_).challenge,v){const x=await Wr("onFetchChallenge",c);let y=null;if(x!==void 0)return x;if(typeof c=="string")if(c.startsWith("{")){pe("parsing JSON challenge");try{y=JSON.parse(c)}catch{throw new Error("Unable to parse JSON challenge.")}}else{pe("fetching challenge from",(v==null?void 0:v.method)||"GET",c),C(X,new URL(c,location.origin),!0);const D=await i(_).fetch(c,{credentials:i(_).credentials||void 0,...v});await Cs(D);const O=D.headers.get("x-altcha-config");O&&su(O);const re=await D.json();if(re&&"his"in re&&re.his){if(pe("requested HIS"),!M)throw new Error("Server requested HIS data but collector is disabled.");return an(Sa(re.his.url,i(X)),{body:JSON.stringify({his:M.export()}),headers:{"content-type":"application/json"},method:"POST"})}re&&"hisResult"in re&&re.hisResult&&pe("HIS result",re.hisResult),y=re}else if(c&&typeof c=="object")try{y=JSON.parse(JSON.stringify(c))}catch{throw new Error("Unable to parse JSON challenge.")}if(qc(y)&&(y=xi(y)),!Gc(y))throw new Error("Challenge validation failed.");return y}function qc(c){return c!==null&&typeof c=="object"&&"challenge"in c}function Gc(c){return!!c&&typeof c=="object"&&"parameters"in c&&!!c.parameters&&typeof c.parameters=="object"&&"algorithm"in c.parameters&&"nonce"in c.parameters&&"salt"in c.parameters&&"keyPrefix"in c.parameters}function Ei(){return document.getElementById(i(Br))}function Yc(c){switch(c){case"checkbox":return ss;case"switch":return cs;case"native":default:return ls}}function Wc(c,v){const x=Object.keys(c).map(D=>D.toLowerCase());let y=v.reduce((D,O)=>(O=O.toLowerCase(),D||(c[O]?O:null)||x.find(re=>O.split("-")[0]===re.split("-")[0])||null),null);return c[y||""]||(y="en"),{language:y,strings:c[y]}}function Jc(c){switch(c){case"bar":return i(_).barPlacement||"bottom";case"floating":return i(_).floatingPlacement||"auto";default:return}}function Zc(){var c,v;if(t.form){const x=w==null?void 0:w.getRootNode(),y=(c=x==null?void 0:x.getElementById)==null?void 0:c.call(x,t.form);return y instanceof HTMLFormElement?y:null}return((v=i(Ue))==null?void 0:v.closest("form"))??null}function _s(c){return i(B)?Array.from(i(B).elements).filter(v=>v.matches(c)):[]}function Xc(c){return _s(l).reduce((x,y)=>{const D=y.name,O=y.value;return D&&O&&(x[D]=/\n/.test(O)?O.replace(new RegExp("(?<!\\r)\\n","g"),`\r
`):O),x},{})}function Qc(){try{return Intl.DateTimeFormat().resolvedOptions().timeZone}catch{}}function Sa(c,v,x){const y=new URL(c,v);if(y.search||(y.search=v.search),x)for(const D in x)x[D]!==void 0&&x[D]!==null&&y.searchParams.set(D,x[D]);return y.toString()}function eu(c){!i(Ce)&&c.currentTarget.checked?(c.preventDefault(),c.currentTarget.checked=!1,i(I)!==te.VERIFYING&&mr()):c.currentTarget.checked||(c.preventDefault(),$t())}function tu(c){i(I)===te.VERIFYING?c.currentTarget.setCustomValidity(i(ht).waitAlert):i(_).validationMessage&&c.currentTarget.setCustomValidity(i(_).validationMessage)}function nu(){Ca(i(_).display),$t()}function ru(){Aa()}function au(c){const v=c.target;i(_).display==="floating"&&v&&!(w!=null&&w.contains(v))&&!v.hasAttribute("data-backdrop")&&!v.closest("[data-popover]")&&i(I)!==te.VERIFIED&&!i(_).floatingPersist&&Si()}function xs(c){const v=c.target;i(rn)==="onfocus"&&i(I)===te.UNVERIFIED&&i(B)&&v instanceof Element&&(i(B).contains(v)||v.form===i(B))&&mr()}function ks(){Ca(i(_).display),$t()}function Es(c){const v=c.target;(v==null?void 0:v.getAttribute("data-code-challenge"))!=="true"&&i(rn)==="onsubmit"&&i(I)===te.UNVERIFIED&&(c.preventDefault(),c.stopPropagation(),C(At,c.submitter,!0),Ci(),mr().then(x=>{x&&!i(W)&&Hn().then(()=>{Ss(i(At))})}))}function iu(c){c.persisted&&(Ca(i(_).display),$t())}function ou(){Aa()}function su(c){var v,x;try{const y=JSON.parse(c);y&&typeof y=="object"&&Jr({serverVerificationFields:(v=y==null?void 0:y.sentinel)==null?void 0:v.fields,serverVerificationTimeZone:(x=y==null?void 0:y.sentinel)==null?void 0:x.timeZone,verifyUrl:y.verifyurl,...y})}catch(y){pe("unable to configure from x-altcha-config header",y)}}function lu(c=20){if(!i(Ue))return;const v=i(_).floatingPlacement;if(!i(Qe)&&(C(Qe,(i(_).floatingAnchor instanceof HTMLElement?i(_).floatingAnchor:i(_).floatingAnchor?document.querySelector(i(_).floatingAnchor):_s(s)[0])||i(B),!0),!i(Qe))){pe("unable to find floating anchor element");return}const x=parseInt(i(_).floatingOffset,10)||12,y=i(Qe).getBoundingClientRect(),D=i(Ue).getBoundingClientRect(),O=document.documentElement.clientHeight,re=document.documentElement.clientWidth,et=!v||v==="auto"?y.bottom+D.height+x+c>O:v==="top",be=Math.max(c,Math.min(re-c-D.width,y.left+y.width/2-D.width/2));if(i(Ue).style.setProperty("--altcha-floating-left",`${be}px`),i(Ue).style.setProperty("--altcha-floating-top",et?`${y.top-(D.height+x)}px`:`${y.bottom+x}px`),i(Ue).setAttribute("data-floating-position",et?"top":"bottom"),i(me)){const ot=i(me).getBoundingClientRect();i(me).style.left=y.left-be+y.width/2-ot.width/2+"px"}}async function cu(c,v){const x=await Wr("onRequestServerVerification",c,v);if(x!==void 0)return x;if(pe("requesting server verification from",i(_).verifyUrl),!i(_).verifyUrl)throw new Error("Parameter verifyUrl must be set for server verification.");const y=await i(_).fetch(Sa(i(_).verifyUrl,i(X)),{body:JSON.stringify({code:v,fields:i(_).serverVerificationFields?Xc():void 0,payload:c,timeZone:i(_).serverVerificationTimeZone?Qc():void 0}),credentials:i(_).credentials||void 0,headers:{"Content-Type":"application/json"},method:"POST"});await Cs(y);const D=await y.json();return D&&typeof D=="object"&&"payload"in D&&D.payload&&H("serververification",D),D}function Ss(c){var v;i(B)&&"requestSubmit"in i(B)?i(B).requestSubmit(c):(v=i(B))!=null&&v.reportValidity()&&(c?c.click():i(B).submit())}function uu(c,v={}){const{domain:x,name:y=i(_).name,maxAge:D,path:O,sameSite:re,secure:et}=v;let be=`${encodeURIComponent(y)}=${encodeURIComponent(c)}`;x&&(be+=`; Domain=${x}`),D!=null&&(be+=`; Max-Age=${D}`),O&&(be+=`; Path=${O}`),re&&(be+=`; SameSite=${re}`),et&&(be+="; Secure"),document.cookie=be}function Ca(c){switch(c){case"bar":case"floating":case"overlay":Si(),(!i(rn)||i(rn)==="off")&&(i(Ve).auto="onsubmit");break;case"standard":Ci()}i(ee)!==c&&C(ee,c,!0)}function fu(c){i(Tt)&&clearTimeout(i(Tt));const v=()=>{i(I)!==te.UNVERIFIED?(C(Ce,!1),Rt(te.EXPIRED)):$t(),H("expired")},x=c*1e3-Date.now();x>=1?C(Tt,setTimeout(v,x),!0):v()}async function Cs(c){var x;if(c.status>=400){if((x=c.headers.get("content-type"))!=null&&x.includes("/json")){let y;try{y=await c.json()}catch{}if(y&&"error"in y)throw new Error(`Server responded with ${c.status} - ${y.error}`)}throw new Error(`Server responded with ${c.status}.`)}const v=c.headers.get("content-type");if(!v||!v.includes("/json"))throw new Error(`Server responded with invalid content-type. Expected application/json, received ${v}.`)}async function As(c){var x;if(!i(xe)){Rt(te.ERROR,"Cannot verify code challenge without PoW payload.");return}Rt(te.VERIFYING);let v=null;if(i(_).verifyUrl)v=await cu(i(xe),c);else if(i(_).verifyFunction)v=await i(_).verifyFunction(i(xe),c);else{Rt(te.ERROR,"Parameter verifyUrl is required for code challenge verification.");return}v!=null&&v.payload&&(C(xe,v.payload,!0),pe("server payload",i(xe))),(v==null?void 0:v.verified)===!0?(pe("verified"),Rt(te.VERIFIED),H("verified",{payload:i(xe)}),i(rn)==="onsubmit"&&Hn().then(()=>{Ss(i(At))})):Rt(te.ERROR,(v==null?void 0:v.reason)||"Verification failed."),i(_).disableAutoFocus||(x=Ei())==null||x.focus()}function Jr(c){Object.assign(i(Ve),{...Object.fromEntries(Object.entries(c).filter(([v,x])=>x!==void 0))})}function du(){return{...i(_)}}function hu(){return i(I)}function Si(){C(ve,!1)}function pe(...c){(i(_).debug||c.some(v=>v instanceof Error))&&console[c[0]instanceof Error?"error":"log"]("ALTCHA",`[name=${i(_).name}]`,...c)}function $t(c=te.UNVERIFIED,v=null){C(Ce,!1),C(dt,v,!0),C(xe,null),i(Xe)&&i(Xe).abort(),i(Tt)&&(clearTimeout(i(Tt)),C(Tt,null)),Rt(c)}function Rt(c,v=null){C(I,c,!0),C(dt,v,!0),H("statechange",{payload:i(xe),state:i(I)})}function Ci(){C(ve,!0),Hn().then(()=>{Aa()})}function Aa(){switch(i(_).display){case"floating":return lu()}C(A,i(A)+1)}async function mr(c={}){var ot,In;const{concurrency:v=Math.max(1,i(_).workers),controller:x=new AbortController,minDuration:y=i(_).minDuration}=c,D=performance.now();let O=null,re=null,et=!1;const be=await Wr("onVerify",c);if(be!==void 0)return be;$t(te.VERIFYING),C(Xe,x,!0);try{if(!u)throw new Error("Secure context (HTTPS) required.");if(i(_).mockError)throw new Error("Mock error.");if(i(_).test)return pe("running test mode with null challenge"),await it(Math.max(0,y-(performance.now()-D))),(ot=i(Xe))!=null&&ot.signal.aborted?($t(),null):(C(xe,btoa(JSON.stringify({challenge:null,solution:null,test:!0})),!0),pe("verified"),Rt(te.VERIFIED),H("verified",{payload:i(xe)}),{payload:i(xe)});if(O=await an(),!O)throw new Error("Failed to fetch challenge.");pe("challenge",O),"configuration"in O&&(pe("re-configuring from challenge",O.configuration),Jr(O.configuration)),O.parameters.expiresAt&&fu(O.parameters.expiresAt),et="_version"in O&&O._version===1;const zt=globalThis.$altcha.algorithms.get(O.parameters.algorithm);if(!zt)throw new Error(`Unsupported algorithm ${O.parameters.algorithm}.`);if(re=await ds({challenge:O,concurrency:v,controller:x,createWorker:zt,counterMode:et?"string":"uint32",onOutOfMemory:Os=>{if(pe("out of memory error received"),H("outofmemory"),i(_).retryOnOutOfMemoryError&&Os>1){const Ns=Math.floor(Os/2);return pe(`retrying with ${Ns} workers...`),Ns}},timeout:i(_).timeout}),(In=i(Xe))!=null&&In.signal.aborted)return $t(),null;if(!re)throw new Error("Failed to find solution.");pe("solution",re),await it(Math.max(0,y-(performance.now()-D))),C(W,O.codeChallenge||i(_).codeChallenge||null,!0),et?C(xe,btoa(JSON.stringify(ki(O,re))),!0):C(xe,btoa(JSON.stringify({challenge:{parameters:O.parameters,signature:O.signature},solution:re})),!0),i(W)?(pe("requesting code verification"),Rt(te.CODE),H("codechallenge",{codeChallenge:i(W)})):i(_).verifyUrl?await As():(pe("verified"),Rt(te.VERIFIED),H("verified",{payload:i(xe)}))}catch(zt){return pe("verification failed",zt),Rt(te.ERROR,String(zt)),null}finally{C(Xe,null)}return{challenge:O,payload:i(xe),solution:re}}var vu={configure:Jr,getConfiguration:du,getState:hu,hide:Si,log:pe,reset:$t,setState:Rt,show:Ci,updateUI:Aa,verify:mr},Ts=Bc();je("scroll",ja,ru),je("click",ja,au),je("pageshow",Dn,iu),je("resize",Dn,ou);var $s=rr(Ts);{var pu=c=>{var v=jc();Y(c,v)};De($s,c=>{i(_).display==="overlay"&&i(ve)&&c(pu)})}var on=ye($s,2),Rs=He(on);{var gu=c=>{var v=Uc(),x=rr(v),y=ye(x,2);{var D=O=>{var re=Dc();Go(re,()=>{var et;return(et=document.querySelector(i(_).overlayContent))==null?void 0:et.innerHTML},!0),Oe(re),Y(O,re)};De(y,O=>{i(_).overlayContent&&O(D)})}je("click",x,nu,!0),Y(c,v)};De(Rs,c=>{i(_).display==="overlay"&&i(ve)&&c(gu)})}var Ai=ye(Rs,2),Ti=He(Ai),$i=He(Ti),Ps=He($i);{let c=nt(()=>i(_).display==="standard"&&i(rn)!=="onsubmit"||i(I)===te.VERIFYING);Gl(Ps,()=>i(Kr),(v,x)=>{x(v,{get id(){return i(Br)},get form(){return t.form},name:"",get required(){return i(c)},get loading(){return i(qr)},get checked(){return i(Ce)},onchange:eu,oninvalid:tu})})}var Ri=ye(Ps,2),mu=He(Ri);{var bu=c=>{var v=pa();Ze(()=>en(v,i(ht).verificationRequired)),Y(c,v)},wu=c=>{var v=pa();Ze(()=>en(v,i(ht).verifying)),Y(c,v)},yu=c=>{var v=pa();Ze(()=>en(v,i(ht).verified)),Y(c,v)},_u=c=>{var v=pa();Ze(()=>en(v,i(ht).label)),Y(c,v)};De(mu,c=>{i(I)===te.CODE&&i(W)?c(bu):i(I)===te.VERIFYING?c(wu,1):i(I)===te.VERIFIED?c(yu,2):c(_u,-1)})}Oe(Ri),Oe($i);var xu=ye($i,2);{var ku=c=>{pi(c,{get strings(){return i(ht)}})};De(xu,c=>{i(Yn)&&c(ku)})}Oe(Ti);var Is=ye(Ti,2);{var Eu=c=>{{let v=nt(()=>i(_).display==="bar"&&i(Yn));gi(c,{get logo(){return i(v)},get strings(){return i(ht)}})}};De(Is,c=>{i(Ea)&&c(Eu)})}var Ls=ye(Is,2);{var Su=c=>{var v=Fc();Tn(v,x=>C(me,x),()=>i(me)),Y(c,v)};De(Ls,c=>{i(_).display==="floating"&&c(Su)})}var Cu=ye(Ls,2);{var Au=c=>{var v=Hc();ui(v),Ze(()=>{Q(v,"form",t.form),Q(v,"name",i(_).name),oc(v,i(xe))}),Y(c,v)};De(Cu,c=>{i(_).setCookie||c(Au)})}Oe(Ai);var Tu=ye(Ai,2);{var $u=c=>{mi(c,{get anchor(){return i(Ue)},onClickOutside:()=>{u&&$t()},get placement(){return i(_).popoverPlacement},role:"alert",variant:"error",get dir(){return i(Yr)},get updateUISignal(){return i(A)},children:(v,x)=>{var y=Bo(),D=rr(y);{var O=be=>{var ot=Vc();Y(be,ot)},re=be=>{var ot=hs(),In=ar(ot,!0);Ze(()=>en(In,i(ht).expired)),Y(be,ot)},et=be=>{var ot=hs(),In=ar(ot,!0);Ze(()=>{Q(ot,"title",i(dt)),en(In,i(ht).error)}),Y(be,ot)};De(D,be=>{!i(dt)&&!u?be(O):!i(dt)&&i(I)===te.EXPIRED?be(re,1):be(et,-1)})}Y(v,y)},$$slots:{default:!0}})},Ru=c=>{var v=Bo(),x=rr(v);ql(x,()=>i(W),y=>{{let D=nt(()=>i(_).codeChallengeDisplay!=="standard");mi(y,{get anchor(){return i(Ue)},get backdrop(){return i(D)},get display(){return i(_).codeChallengeDisplay},onClose:()=>{$t()},get placement(){return i(_).popoverPlacement},role:"dialog",get"aria-label"(){return i(ht).verificationRequired},get dir(){return i(Yr)},get updateUISignal(){return i(A)},children:(O,re)=>{var et=zc(),be=rr(et);fs(be,{get audioUrl(){return i(S)},get imageUrl(){return i(ne)},onCancel:()=>$t(),onReload:()=>mr(),onSubmit:zt=>As(zt),get codeChallenge(){return i(W)},get config(){return i(_)},get strings(){return i(ht)}});var ot=ye(be,2);{var In=zt=>{gi(zt,{get logo(){return i(Yn)},get strings(){return i(ht)}})};De(ot,zt=>{i(Ea)&&i(_).codeChallengeDisplay!=="standard"&&zt(In)})}Y(O,et)},$$slots:{default:!0}})}}),Y(c,v)};De(Tu,c=>{i(dt)||i(I)===te.EXPIRED||!u?c($u):i(W)&&i(I)===te.CODE&&c(Ru,1)})}Oe(on),Tn(on,c=>C(Ue,c),()=>i(Ue)),Ze(c=>{Q(on,"data-state",i(I)),Q(on,"data-display",i(_).display||void 0),Q(on,"data-placement",c),Q(on,"data-visible",i(ve)||void 0),Q(on,"dir",i(Yr)),Q(Ri,"for",i(Br)),on.dir=on.dir},[()=>Jc(i(_).display)]),Y(e,Ts);var Pu=fn(vu);return o(),Pu}typeof window<"u"&&window.customElements&&!customElements.get("altcha-widget")&&customElements.define("altcha-widget",$n(Kc,{auto:{type:"String"},challenge:{type:"String"},configuration:{type:"String"},display:{type:"String"},form:{type:"String"},language:{type:"String"},name:{type:"String"},theme:{type:"String"},type:{type:"String"},workers:{type:"Number"}},[],["configure","getConfiguration","getState","hide","log","reset","setState","show","updateUI","verify"]));const vs=`(function() {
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
`,ps=typeof self<"u"&&self.Blob&&new Blob(["(self.URL || self.webkitURL).revokeObjectURL(self.location.href);",vs],{type:"text/javascript;charset=utf-8"});function bi(e){let t;try{if(t=ps&&(self.URL||self.webkitURL).createObjectURL(ps),!t)throw"";const n=new Worker(t,{name:e==null?void 0:e.name});return n.addEventListener("error",()=>{(self.URL||self.webkitURL).revokeObjectURL(t)}),n}catch{return new Worker("data:text/javascript;charset=utf-8,"+encodeURIComponent(vs),{name:e==null?void 0:e.name})}}const gs=`(function() {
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
`,ms=typeof self<"u"&&self.Blob&&new Blob(["(self.URL || self.webkitURL).revokeObjectURL(self.location.href);",gs],{type:"text/javascript;charset=utf-8"});function wi(e){let t;try{if(t=ms&&(self.URL||self.webkitURL).createObjectURL(ms),!t)throw"";const n=new Worker(t,{name:e==null?void 0:e.name});return n.addEventListener("error",()=>{(self.URL||self.webkitURL).revokeObjectURL(t)}),n}catch{return new Worker("data:text/javascript;charset=utf-8,"+encodeURIComponent(gs),{name:e==null?void 0:e.name})}}return Nc(`:root {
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
}`),$altcha.algorithms.set("SHA-256",()=>new wi),$altcha.algorithms.set("SHA-384",()=>new wi),$altcha.algorithms.set("SHA-512",()=>new wi),$altcha.algorithms.set("PBKDF2/SHA-256",()=>new bi),$altcha.algorithms.set("PBKDF2/SHA-384",()=>new bi),$altcha.algorithms.set("PBKDF2/SHA-512",()=>new bi),Ds}Zu();const Ra=()=>{};function Xu(E,k){return E!=E?k==k:E!==k||E!==null&&typeof E=="object"||typeof E=="function"}function Qu(E,k,P){if(E==null)return k(void 0),Ra;const J=tf(()=>E.subscribe(k,P));return J.unsubscribe?()=>J.unsubscribe():J}const br=[];function ef(E,k=Ra){let P=null;const J=new Set;function $e(ge){if(Xu(E,ge)&&(E=ge,P)){const ce=!br.length;for(const ke of J)ke[1](),br.push(ke,E);if(ce){for(let ke=0;ke<br.length;ke+=2)br[ke][0](br[ke+1]);br.length=0}}}function Ne(ge){$e(ge(E))}function T(ge,ce=Ra){const ke=[ge,ce];return J.add(ke),J.size===1&&(P=k($e,Ne)||Ra),ge(E),()=>{J.delete(ke),J.size===0&&P&&(P(),P=null)}}return{set:$e,update:Ne,subscribe:T}}function Ta(E){let k;return Qu(E,P=>k=P)(),k}let Oi=!1;function tf(E){var k=Oi;try{return Oi=!0,E()}finally{Oi=k}}function Fs(E){const k={get:P=>Ta(k.store)[P],set:(P,J)=>{typeof P=="string"?Object.assign(Ta(k.store),{[P]:J}):Object.assign(Ta(k.store),P),k.store.set(Ta(k.store))},store:ef(E)};return k}globalThis.$altcha=globalThis.$altcha||{algorithms:new Map,defaults:Fs({}),i18n:Fs({}),instances:new Set,plugins:new Set};const nf={ariaLinkLabel:"Altcha (官方网站)",enterCode:"输入代码",enterCodeAria:"输入您听到的代码。按空格键播放音频。",error:"验证失败。稍后再试。",expired:"验证已过期。请重试。",footer:'由 <a href="https://altcha.org/" target="_blank" rel="noopener" aria-label="Altcha (官方网站，在新标签页中打开)">ALTCHA</a> 保护',getAudioChallenge:"获取音频挑战",label:"我不是机器人",loading:"加载中...",reload:"重新加载",verify:"验证",verificationRequired:"需要验证！",verified:"已验证",verifying:"正在验证...",waitAlert:"正在验证... 请稍等。",cancel:"取消",enterCodeFromImage:"为继续操作，请输入下图中显示的验证码。"};globalThis.$altcha.i18n.set("zh-cn",nf);let Xr=null;const Ni=new WeakMap;function rf(){return window.turnstile?Promise.resolve(window.turnstile):Xr||(Xr=new Promise((E,k)=>{const P=document.createElement("script"),J=()=>{clearTimeout($e),P.remove(),Xr=null,k(new Error("Turnstile 服务无法加载，请稍后重试"))},$e=window.setTimeout(J,15e3);P.src="https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit",P.async=!0,P.addEventListener("error",J,{once:!0}),P.addEventListener("load",()=>{clearTimeout($e),window.turnstile?E(window.turnstile):J()},{once:!0}),document.head.append(P)}),Xr)}async function af(E,k,P,J,$e){var T;const Ne=await rf();if(J.aborted)throw new DOMException("已取消","AbortError");return(T=Ni.get(E))==null||T(),new Promise((ge,ce)=>{let ke=!1,Fe;const fe=(Ee,Z)=>{clearTimeout(Re),!ke&&(ke=!0,Ee?ge(Ee):ce(Z??new Error("Turnstile 未完成，请重新验证")))},se=()=>{Fe&&Ne.remove(Fe),Ni.delete(E),J.removeEventListener("abort",se),fe(void 0,new DOMException("已取消","AbortError"))},Re=window.setTimeout(()=>{Fe&&Ne.remove(Fe),fe(void 0,new Error("Turnstile 验证超时，请重试"))},12e4);J.addEventListener("abort",se,{once:!0}),Ni.set(E,se);try{Fe=Ne.render(E,{sitekey:k,action:P,language:"zh-CN",callback:Ee=>fe(Ee),"error-callback":()=>{$e(),fe()},"expired-callback":()=>{$e(),fe(void 0,new Error("Turnstile 验证已过期，请重试"))}})}catch(Ee){J.removeEventListener("abort",se),fe(void 0,Ee instanceof Error?Ee:new Error("Turnstile 无法显示，请重试"))}})}const of=ae.forwardRef(function({purpose:k},P){const J=ae.useRef(null),$e=ae.useRef(async()=>{throw new Error("人机验证尚未就绪")}),Ne=ae.useRef(()=>{}),[T,ge]=ae.useState(""),[ce,ke]=ae.useState(0);return ae.useImperativeHandle(P,()=>({solve:Fe=>$e.current(Fe),reset:()=>Ne.current()}),[]),ae.useEffect(()=>{const Fe=J.current;if(!Fe)return;const fe=new AbortController,se=document.createElement("altcha-widget"),Re=document.createElement("div");se.setAttribute("language","zh-cn"),se.setAttribute("workers","2"),Fe.append(se);let Ee=null,Z=null;const de=async Te=>{if(fe.signal.aborted)throw new Error("人机验证已取消");if((Z==null?void 0:Z.purpose)===Te&&Z.expires>Date.now())return Z.result;if(Ee){if(Ee.purpose===Te)return Ee.promise;await Ee.promise.catch(()=>{})}const Pt=(async()=>{var yt;ge("");const Pe=crypto.randomUUID().replaceAll("-",""),ue=await wr(`/auth/human/challenge?purpose=${encodeURIComponent(Te)}`,"GET",void 0,{traceId:Pe});if(fe.signal.aborted)throw new Error("人机验证已取消");let Ie;if(ue.provider==="turnstile"){se.remove(),Re.replaceChildren(),Fe.append(Re);const ze=performance.now(),Be=await af(Re,ue.sitekey??"",Te,fe.signal,()=>{Z=null,ge("Turnstile 验证已失效，请重新验证")});if(await new Promise(le=>{var Ke;const we=setTimeout(le,Math.max(0,Number(((Ke=ue.parameters.data)==null?void 0:Ke.minimumSeconds)??2)*1e3-(performance.now()-ze)));fe.signal.addEventListener("abort",()=>{clearTimeout(we),le()},{once:!0})}),fe.signal.aborted)throw new Error("人机验证已取消");Ie={altcha:btoa(JSON.stringify({challenge:{signature:ue.signature}})),turnstile:Be,traceId:Pe}}else{Re.remove(),se.isConnected||Fe.append(se),se.reset(),await se.configure({challenge:ue,auto:"off",workers:2,language:"zh-cn",minDuration:Number(((yt=ue.parameters.data)==null?void 0:yt.minimumSeconds)??2)*1e3,humanInteractionSignature:!1});const ze=await se.verify({controller:fe});if(!(ze!=null&&ze.payload)||fe.signal.aborted)throw new Error("人机验证未完成，请重试");Ie={altcha:ze.payload,traceId:Pe}}return Z={purpose:Te,result:Ie,expires:Number(ue.parameters.expiresAt)*1e3},Ie})();Ee={purpose:Te,promise:Pt};try{return await Pt}catch(Pe){throw fe.signal.aborted||ge(ji(Pe,{}).message),Pe}finally{(Ee==null?void 0:Ee.promise)===Pt&&(Ee=null)}};$e.current=de,Ne.current=()=>{Z=null,ke(Te=>Te+1)};const vt=()=>{(se.getState()==="expired"||se.getState()==="error")&&(Z=null)};return se.addEventListener("statechange",vt),de(k).catch(()=>{}),()=>{fe.abort(),se.removeEventListener("statechange",vt),se.remove(),Re.remove()}},[k,ce]),R.jsxs("div",{className:"stack","data-tour":"human-verification",children:[R.jsx("div",{ref:J,className:"human-verification","aria-label":"人机验证"}),T&&R.jsxs(Jn,{tone:"bad",children:[T,R.jsx(Ln,{type:"button",variant:"link",onClick:()=>ke(Fe=>Fe+1),children:"重新验证"})]})]})}),Mi={login:"欢迎回来",reset:"恢复账户",register:"创建账户"},sf={login:"登录 Weir，管理你的节点与订阅。",reset:"通过邮箱验证码设置新密码。原有会话会被撤销。",register:"邀请码可附带初始套餐；其余节点与订阅权限由管理员分配。"},lf={invalid_email:"email",email_taken:"email",email_suffix_denied:"email",email_disposable:"email",email_mx_missing:"email",email_mx_unavailable:"email",email_verification_required:"email",weak_password:"password",invalid_password:"password",invalid_credentials:"password",invalid_verification_code:"code",invalid_email_code:"code",invalid_code:"code",invalid_second_factor:"code",invalid_access_code:"invite_code",access_code_cooldown:"invite_code",second_factor_required:"code"};function mf({done:E}){var er,yn,_n,xn,kn,En,Sn,xr,kr,aa;const k=ae.useId(),P=ae.useRef(null),[J,$e]=Ou(),Ne=J.get("auth"),T=Ne==="verify"?"register":Ne==="reset"||Ne==="register"?Ne:"login",ge=Nu();Mu({page:"登录",tab:Mi[T]});const ce=ju({queryKey:["auth-policy"],queryFn:()=>wr("/public"),retry:!1}),[ke,Fe]=ae.useState(""),[fe,se]=ae.useState(""),[Re,Ee]=ae.useState(""),[Z,de]=ae.useState(""),[vt,Te]=ae.useState(""),[Pt,Pe]=ae.useState(""),[ue,Ie]=ae.useState(!1),[yt,ze]=ae.useState(null),[Be,le]=ae.useState(""),we=ae.useMemo(()=>Du(yt),[yt]),Ke=V=>ze(ji(V,lf)),[Me,We]=ae.useState(0),st=ae.useRef(null),[Zn,It]=ae.useState(!1),[sn,Pa]=ae.useState("");Uu(Z?"验证身份":Mi[T]);const Lt=!Z&&(T!=="login"||Zn||!!((er=ce.data)!=null&&er.human_login_required)),Ia=V=>{V instanceof qu&&(V.code==="human_verification_required"||V.code==="human_verification_invalid")&&It(!0),Ke(V)},_t=ae.useRef(null),On=ae.useRef(E);On.current=E;const[ln,Ot]=ae.useState("");ae.useEffect(()=>{var xt;if(Ot(""),T!=="login"||Z||!((xt=ce.data)!=null&&xt.passkey_enabled))return;const V=new AbortController;return _t.current=V,Yu(V.signal).then(Nt=>{Nt&&!V.signal.aborted&&($e({},{replace:!0}),On.current())}).catch(Nt=>{V.signal.aborted||Ot(`通行密钥暂不可用：${ji(Nt,{}).message}仍可使用密码登录。`)}),()=>{V.abort(),_t.current===V&&(_t.current=null)}},[T,Z,(yn=ce.data)==null?void 0:yn.passkey_enabled,$e]),ae.useEffect(()=>{if(!Me)return;const V=window.setTimeout(()=>We(xt=>Math.max(0,xt-1)),1e3);return()=>clearTimeout(V)},[Me]),ae.useEffect(()=>{de(""),Te(""),se(""),Ee(""),ze(null),It(!1)},[T]);const Bt=T==="register"&&!((_n=ce.data)!=null&&_n.registration_enabled)||T==="reset"&&!((xn=ce.data)!=null&&xn.password_reset),na=!!Z||T==="reset"||T==="register"&&((kn=ce.data)==null?void 0:kn.email_verification);function Xn(V){ue||(de(""),Te(""),ze(null),le(""),$e(V==="login"?{}:{auth:V},{replace:!0}))}function ra(){se(""),Te(""),$e({},{replace:!0}),E()}async function Qn(){var V,xt,Nt,Mt;if(!Bt){(V=_t.current)==null||V.abort(),Ie(!0),ze(null),le("");try{if(Z){await wr("/auth/mfa","POST",{challenge:Z,code:vt}),ra();return}if(T==="login"){const cn=Lt?await((xt=st.current)==null?void 0:xt.solve("login")):void 0;if(Lt&&!cn)throw new Error("请等待人机验证就绪");const Er=await wr("/auth/login","POST",{email:ke,password:fe,website:sn,altcha:cn==null?void 0:cn.altcha},{traceId:cn==null?void 0:cn.traceId});se(""),Er.mfa_required&&Er.challenge?(de(Er.challenge),Te("")):ra();return}const Cn=T==="reset"?"/auth/reset":"/auth/register",tr=await((Nt=st.current)==null?void 0:Nt.solve(T));if(!tr)throw new Error("请等待人机验证就绪");await wr(Cn,"POST",{email:ke,password:fe,code:vt,invite_code:T==="register"?Pt:void 0,website:sn,altcha:tr.altcha,turnstile:tr.turnstile},{traceId:tr.traceId}),Xn("login"),se(""),Ee(""),Te(""),$e({},{replace:!0}),le(T==="reset"?"密码已重设，请使用新密码登录。":"账户创建成功，请登录查看初始套餐与授权。")}catch(Cn){Ia(Cn)}finally{(Mt=st.current)==null||Mt.reset(),Ie(!1)}}}async function _r(){var V,xt,Nt;if(!(!((V=P.current)!=null&&V.reportValidity())||ue||Me)){Ie(!0),ze(null),le("");try{const Mt=await((xt=st.current)==null?void 0:xt.solve("email"));if(!Mt)throw new Error("请等待人机验证就绪");const Cn=await wr("/auth/email","POST",{email:ke,purpose:T==="reset"?"reset":"register",invite_code:T==="register"?Pt:void 0,altcha:Mt.altcha,turnstile:Mt.turnstile,website:sn},{traceId:Mt.traceId});We(Cn.retry_after??60),le(`若此邮箱符合条件，验证码将发送到邮箱；请检查收件箱与垃圾邮件。验证码 ${Cn.expires_in??600} 秒有效。`)}catch(Mt){Ke(Mt)}finally{(Nt=st.current)==null||Nt.reset(),Ie(!1)}}}return R.jsxs("main",{className:"auth-screen",children:[R.jsx(Fu,{demo:!0,centerLon:-35}),R.jsxs("div",{className:"auth-container",children:[R.jsx("a",{href:"/",className:"auth-brand","aria-label":`${ge.name} 首页`,children:R.jsx(Hu,{})}),R.jsx("h1",{className:"auth-title",children:Z?"验证你的身份":Mi[T]}),R.jsx("p",{className:"auth-subtitle",children:Z?"输入身份验证器中的六位验证码，或使用一枚未使用的恢复码。":T==="login"?`登录 ${ge.name}，管理你的节点与订阅。`:sf[T]}),R.jsx(Vu,{className:"auth-card",size:"lg",children:R.jsxs(zu,{children:[ce.isPending&&R.jsx("p",{className:"auth-hint",role:"status",children:"正在读取登录方式…"}),ce.isError&&R.jsxs(Jn,{tone:"bad",children:["登录方式暂时无法读取。",R.jsx(Ln,{type:"button",variant:"link",onClick:()=>ce.refetch(),children:"重新读取"})]}),Bt&&!ce.isPending?R.jsx("div",{className:"stack",children:R.jsx(Jn,{tone:"warn",role:"status",children:ce.isError?"当前账户策略未知，请重新读取后再继续。":T==="register"?"注册暂未开放，请联系管理员创建账户。":"尚未配置邮件服务，无法找回密码。"})}):R.jsxs(Bu,{busy:ue,errors:we,onSubmit:()=>void Qn(),className:"auth-form",children:[R.jsxs("div",{className:"auth-honeypot","aria-hidden":"true",inert:!0,children:[R.jsx("label",{htmlFor:k+"website",children:"网站"}),R.jsx(Ii,{id:k+"website",name:"website",autoComplete:"off",tabIndex:-1,value:sn,onChange:V=>Pa(V.target.value)})]}),!1,!Z&&R.jsx(Zr,{label:"邮箱",htmlFor:k+"email",name:"email",children:R.jsx(Ii,{ref:P,id:k+"email",type:"email",autoComplete:T==="login"?"username webauthn":"username",required:!0,value:ke,onChange:V=>Fe(V.target.value),placeholder:"you@example.com"})}),!Z&&R.jsx(Zr,{label:T==="reset"?"新密码":"密码",htmlFor:k+"password",name:"password",hint:T!=="login"?"至少 6 个字符。":void 0,customError:T!=="login"&&fe?Gu(fe):"",children:R.jsx(Li,{id:k+"password",autoComplete:T==="login"?"current-password":"new-password",required:!0,value:fe,onChange:V=>se(V.target.value)})}),!Z&&(T==="reset"||T==="register")&&R.jsx(Zr,{label:"确认密码",htmlFor:k+"confirm",customError:Re&&Re!==fe?"两次输入的密码不一致":"",children:R.jsx(Li,{id:k+"confirm",autoComplete:"new-password",required:!0,value:Re,onChange:V=>Ee(V.target.value)})}),T==="register"&&((En=ce.data)==null?void 0:En.invite_required)&&R.jsx(Zr,{label:"邀请码",name:"invite_code",hint:"由管理员提供，一码一用；发送验证码前会先校验。",children:R.jsx(Li,{required:!0,minLength:51,maxLength:51,autoComplete:"off",value:Pt,onChange:V=>Pe(V.target.value.trim())})}),na&&R.jsxs(Zr,{label:Z?"验证码 / 恢复码":"邮箱验证码",htmlFor:k+"code",name:"code",children:[R.jsx(Ii,{id:k+"code",autoComplete:"one-time-code",autoFocus:!!Z,required:!0,value:vt,onChange:V=>Te(V.target.value.trim())}),!Z&&R.jsx(Ln,{type:"button",variant:"outline",disabled:Me>0,onClick:_r,children:Me?`${Me} 秒后重新发送`:"发送验证码"})]}),Lt&&R.jsx(of,{ref:st,purpose:T}),yt&&!yt.field&&R.jsx(Jn,{tone:"bad",children:yt.message}),ln&&T==="login"&&R.jsx(Jn,{tone:"warn",children:ln}),T==="register"&&!!((xr=(Sn=ce.data)==null?void 0:Sn.registration_email_suffixes)!=null&&xr.length)&&R.jsxs(Jn,{children:["允许的邮箱后缀：",ce.data.registration_email_suffixes.join("、")]}),Be&&R.jsx(Jn,{tone:"ok",role:"status",children:Be}),R.jsxs(Ln,{type:"submit",disabled:ce.isPending||!!Bt,busy:ue,busyText:"正在验证…",children:[Z?"验证并登录":T==="login"?"登录":T==="reset"?"重设密码":"创建账户",R.jsx(Wu,{size:16})]})]},`${T}:${Z?"second-factor":"credentials"}`),R.jsxs("nav",{className:"auth-links","aria-label":"账户操作",children:[Z?R.jsxs(Ln,{type:"button",variant:"link",disabled:ue,onClick:()=>{de(""),Te(""),ze(null)},children:[R.jsx(js,{size:14}),"重新登录"]}):T!=="login"?R.jsxs(Ln,{type:"button",variant:"link",disabled:ue,onClick:()=>Xn("login"),children:[R.jsx(js,{size:14}),"返回登录"]}):R.jsxs(R.Fragment,{children:[((kr=ce.data)==null?void 0:kr.password_reset)&&R.jsx(Ln,{type:"button",variant:"link",disabled:ue,onClick:()=>Xn("reset"),children:"忘记密码"}),((aa=ce.data)==null?void 0:aa.registration_enabled)&&R.jsx(Ln,{type:"button",variant:"link",onClick:()=>Xn("register"),children:"注册账户"})]}),Ku(ge.support_url)&&R.jsx("a",{href:ge.support_url,target:"_blank",rel:"noopener noreferrer",className:"text-meta text-[var(--weir-ink-3)] underline underline-offset-4 hover:text-[var(--weir-ink)]",children:"帮助与支持"})]})]})})]})]})}export{mf as LoginPage};
