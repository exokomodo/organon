// Organon Live Web Visualizer — Copyright 2026 ExoKomodo (MIT-0).
var te="organon.hub.token",Ce="X-Organon-Token";function ge(o,e,t){let s=new URLSearchParams(o.search),n=s.get("token")?.trim()||null,d=s.get("gate")?.trim()||null,i=n,c=!1;if(n){if(e)try{e.setItem(te,n)}catch{}s.delete("token"),c=!0}else if(e)try{i=e.getItem(te)?.trim()||null}catch{i=null}let m=s.toString(),a=o.pathname+(m?`?${m}`:"")+(o.hash||"");if(c&&t)try{t.replaceState(null,"",a)}catch{}let v=Te(o.pathname);return{token:i,tokenScrubbed:c,initialRunId:v,initialGateId:d,scrubbedUrl:a}}function Te(o){let e=/^\/runs\/([^/?#]+)\/?$/.exec(o);if(!e)return null;try{return decodeURIComponent(e[1])}catch{return e[1]}}var se=class extends Error{status;code;details;constructor(e,t,s,n){super(s),this.name="ApiError",this.status=e,this.code=t,this.details=n}},ie=class{token;baseUrl;fetchImpl;constructor(e){this.token=e?.token??null,this.baseUrl=(e?.baseUrl??"").replace(/\/+$/,""),this.fetchImpl=e?.fetchImpl??((...t)=>fetch(...t))}setToken(e){this.token=e?.trim()||null}getToken(){return this.token}hasToken(){return!!(this.token&&this.token.length>0)}async request(e,t,s){let n={Accept:"application/json"};e==="POST"&&(n["Content-Type"]="application/json",this.token&&(n[Ce]=this.token));let d=await this.fetchImpl(`${this.baseUrl}${t}`,{method:e,headers:n,body:e==="POST"?JSON.stringify(s??{}):void 0,credentials:"same-origin"}),i=await d.text(),c=null;if(i.trim().length>0)try{c=JSON.parse(i)}catch{c=null}if(!d.ok){let m=c,a=m?.error?.code??`HTTP_${d.status}`,v=m?.error?.message??(i.trim()||`Request failed with HTTP ${d.status}`);throw new se(d.status,a,v,m?.error?.details)}return c}getHealth(){return this.request("GET","/healthz")}listRuns(){return this.request("GET","/api/runs")}getRun(e){return this.request("GET",`/api/runs/${encodeURIComponent(e)}`)}getRunState(e){return this.request("GET",`/api/runs/${encodeURIComponent(e)}/state`)}getNodeDetail(e,t){return this.request("GET",`/api/runs/${encodeURIComponent(e)}/nodes/${encodeURIComponent(t)}`)}getEvents(e,t){let s=new URLSearchParams;t?.afterSeq!==void 0&&t.afterSeq>0&&s.set("after_seq",String(t.afterSeq)),t?.limit!==void 0&&t.limit>0&&s.set("limit",String(t.limit)),t?.nodeId&&s.set("node_id",t.nodeId),t?.eventTypes&&t.eventTypes.length>0&&s.set("event_types",t.eventTypes.join(","));let n=s.toString();return this.request("GET",`/api/runs/${encodeURIComponent(e)}/events${n?`?${n}`:""}`)}listCheckpoints(e){return this.request("GET",`/api/runs/${encodeURIComponent(e)}/checkpoints`)}getCheckpointDetail(e,t){return this.request("GET",`/api/runs/${encodeURIComponent(e)}/checkpoints/${encodeURIComponent(t)}`)}createCheckpoint(e,t){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/checkpoints`,{label:t})}resolveGate(e,t,s){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/gates/${encodeURIComponent(t)}/resolve`,s)}overrideNode(e,t,s){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/nodes/${encodeURIComponent(t)}/override`,s)}pauseRun(e,t="operator",s){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/pause`,{actor:t,reason:s})}resumeRun(e,t="operator",s){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/resume`,{actor:t,reason:s})}rollbackRun(e,t){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/rollback`,t)}};var me={task:{width:212,height:78,shape:"rounded-rect"},verification:{width:222,height:82,shape:"hexagon"},gate:{width:204,height:82,shape:"octagon"},fanout:{width:112,height:92,shape:"bar"},join:{width:112,height:92,shape:"bar"},subgraph:{width:226,height:86,shape:"compound-card"}},_e=76,Me=34,Ie=68,Ne=40,Ae=28,qe=24,le=44,Oe=46,He=38,ae=48,re=44;function ce(o,e){let t=me[o]??me.task,s="slate";switch(e){case"pending":s="slate";break;case"ready":s="cyan";break;case"in_progress":s="blue";break;case"blocked":s="amber";break;case"passed":s="emerald";break;case"failed":s="crimson";break;case"skipped":s="dimmed";break}return{kind:o,status:e,shape:t.shape,width:t.width,height:t.height,palette:s,pulse:e==="in_progress",strikethrough:e==="skipped",showProgress:e==="in_progress"}}function Pe(o,e){let t=Math.max(1,e),s=Math.max(0,o);return s===0?"muted":s>=t?"exhausted":s===t-1||s/t>=.66?"warn":"active"}function ye(o,e){let t=new Set(o.map(h=>h.id)),s=[...e].filter(h=>t.has(h.from)&&t.has(h.to)).sort((h,l)=>h.id.localeCompare(l.id)),n=[],d=[];for(let h of s)h.is_back_edge||h.from===h.to?d.push(h):n.push(h);let i=new Map;for(let h of o)i.set(h.id,[]);for(let h of n)i.get(h.from)?.push(h);let c=new Map,m=[...t].sort((h,l)=>h.localeCompare(l)),a=new Set,v=h=>{c.set(h,1);let l=i.get(h)??[];for(let f of l){let p=c.get(f.to)??0;p===1?a.add(f.id):p===0&&v(f.to)}c.set(h,2)};for(let h of m)(c.get(h)??0)===0&&v(h);let k=[];for(let h of n)a.has(h.id)?d.push({...h,is_back_edge:!0}):k.push(h);return d.sort((h,l)=>h.id.localeCompare(l.id)),{forwardEdges:k,backEdges:d}}function De(o,e){let t={total:0,passed:0,failed:0,inProgress:0,blocked:0,ready:0,pending:0,skipped:0},s=n=>{let d=e.get(n)??[];for(let i of d){if((e.get(i.id)??[]).length>0){s(i.id);continue}switch(t.total+=1,i.status){case"passed":t.passed+=1;break;case"failed":t.failed+=1;break;case"in_progress":t.inProgress+=1;break;case"blocked":t.blocked+=1;break;case"ready":t.ready+=1;break;case"pending":t.pending+=1;break;case"skipped":t.skipped+=1;break}}};return s(o),t}function Ge(o,e,t,s){let n=new Map;if(o.length===0)return{width:0,height:0,placements:n};let d=new Set(o),i=[...o].sort((u,$)=>u.localeCompare($)),c=new Map,m=new Map;for(let u of i)c.set(u,[]),m.set(u,[]);let a=new Set;for(let u of t){if(u.from===u.to||!d.has(u.from)||!d.has(u.to))continue;let $=`${u.from}\0${u.to}`;a.has($)||(a.add($),c.get(u.from).push(u.to),m.get(u.to).push(u.from))}let v=new Map,k=new Map;for(let u of i)v.set(u,[]),k.set(u,[]);let h=new Map,l=new Set,f=u=>{h.set(u,1);for(let $ of(c.get(u)??[]).sort((E,_)=>E.localeCompare(_))){let E=h.get($)??0;E===1?l.add(`${u}\0${$}`):E===0&&f($)}h.set(u,2)};for(let u of i)(h.get(u)??0)===0&&f(u);for(let u of i)for(let $ of c.get(u)??[])l.has(`${u}\0${$}`)||(v.get(u).push($),k.get($).push(u));let p=new Map,b=new Map,I=[];for(let u of i){let $=k.get(u).length;p.set(u,$),b.set(u,0),$===0&&I.push(u)}let w=0;for(;w<I.length;){let u=I[w++],$=b.get(u)??0;for(let E of v.get(u)??[]){let _=$+1;_>(b.get(E)??0)&&b.set(E,_);let R=(p.get(E)??1)-1;p.set(E,R),R===0&&I.push(E)}}let T=0;for(let u of b.values())u>T&&(T=u);let x=Array.from({length:T+1},()=>[]);for(let u of i)x[b.get(u)??0].push(u);let N=new Map;(()=>{for(let u of x)u.forEach(($,E)=>N.set($,E))})();let Y=(u,$)=>{let E=x[u],_=new Map;for(let R of E){let M=$.get(R)??[];if(M.length===0)_.set(R,N.get(R)??0);else{let q=0;for(let j of M)q+=N.get(j)??0;_.set(R,q/M.length)}}E.sort((R,M)=>{let q=(_.get(R)??0)-(_.get(M)??0);return Math.abs(q)>1e-6?q:R.localeCompare(M)}),E.forEach((R,M)=>N.set(R,M))};for(let u=0;u<4;u++){for(let $=1;$<x.length;$++)Y($,k);for(let $=x.length-2;$>=0;$--)Y($,v)}let C=s==="LR"?_e:Ie,D=s==="LR"?Me:Ne,G=[],F=[];for(let u of x){let $=0,E=0;for(let _=0;_<u.length;_++){let R=e.get(u[_])??{width:200,height:76},M=s==="LR"?R.width:R.height,q=s==="LR"?R.height:R.width;M>$&&($=M),E+=q,_>0&&(E+=D)}G.push($),F.push(E)}let B=Math.max(0,...F),H=0;for(let u=0;u<x.length;u++){let $=x[u],E=G[u],_=F[u],R=(B-_)/2;for(let M=0;M<$.length;M++){let q=$[M],j=e.get(q)??{width:200,height:76};if(s==="LR"){let W=H+(E-j.width)/2,g=R;n.set(q,{id:q,x:W,y:g,width:j.width,height:j.height,rank:u,order:M}),R+=j.height+D}else{let W=R,g=H+(E-j.height)/2;n.set(q,{id:q,x:W,y:g,width:j.width,height:j.height,rank:u,order:M}),R+=j.width+D}}H+=E,u<x.length-1&&(H+=C)}return{width:s==="LR"?H:B,height:s==="LR"?B:H,placements:n}}function $e(o,e,t){let s=t?.orientation??"LR",n=t?.collapsedSubgraphs??new Set,d=new Map;for(let g of o)d.set(g.id,g);let i=ye(o,e);if(o.length===0)return{orientation:s,width:640,height:360,bounds:{minX:0,minY:0,maxX:640,maxY:360},nodes:[],containers:[],forwardEdges:[],backEdges:[],fas:i};let c=new Map,m=[];for(let g of o){let S=g.parent_node_id&&d.has(g.parent_node_id)&&g.parent_node_id!==g.id?g.parent_node_id:null;if(S){let L=c.get(S)??[];L.push(g),c.set(S,L)}else m.push(g)}let a=new Set,v=new Map;for(let g of o)(g.kind==="subgraph"||(c.get(g.id)?.length??0)>0)&&(a.add(g.id),v.set(g.id,De(g.id,c)));let k=new Map;for(let g of o){let S=g.parent_node_id&&d.has(g.parent_node_id)&&g.parent_node_id!==g.id?g.parent_node_id:null;k.set(g.id,S)}let h=(g,S)=>{let L=g,P=new Set;for(;L&&!P.has(L);){if(S.has(L))return L;P.add(L),L=k.get(L)??null}return null},l=g=>{let S=[],L=g,P=new Set;for(;L&&!P.has(L);)S.push(L),P.add(L),L=k.get(L)??null;for(let A=S.length-1;A>=0;A--)if(n.has(S[A])&&a.has(S[A]))return S[A];return g},f=g=>{let S=g.map(O=>O.id),L=new Set(S),P=new Map,A=new Map;for(let O of g){let K=c.get(O.id)??[];if(a.has(O.id)&&!n.has(O.id)&&K.length>0){let U=f(K);A.set(O.id,U);let ne=ce(O.kind,O.status),de=Math.max(ne.width,U.width+Ae*2),Z=Math.max(ne.height,U.height+le+qe*2);P.set(O.id,{width:de,height:Z})}else{let U=ce(O.kind,O.status);P.set(O.id,{width:U.width,height:U.height})}}let V=[];for(let O of i.forwardEdges){let K=h(O.from,L),Q=h(O.to,L);K&&Q&&K!==Q&&V.push({from:K,to:Q})}let z=Ge(S,P,V,s);return{width:z.width,height:z.height,placements:z.placements,childScopes:A}},p=f(m),b=new Map,I=(g,S,L,P)=>{for(let[A,V]of g.placements){let z=d.get(A),O=a.has(A),K=O&&n.has(A),Q=S+V.x,U=L+V.y,ne=ce(z.kind,z.status),de={id:A,node:z,x:Q,y:U,width:V.width,height:V.height,rank:V.rank,order:V.order,isContainer:O,collapsed:K,depth:P,progress:v.get(A),visual:ne};b.set(A,de);let Z=g.childScopes.get(A);if(Z){let Re=Q+(V.width-Z.width)/2,Le=U+le+(V.height-le-Z.height)/2;I(Z,Re,Le,P+1)}}};I(p,0,0,0);let w=Number.POSITIVE_INFINITY,T=Number.POSITIVE_INFINITY,x=Number.NEGATIVE_INFINITY,N=Number.NEGATIVE_INFINITY;for(let g of b.values())w=Math.min(w,g.x),T=Math.min(T,g.y),x=Math.max(x,g.x+g.width),N=Math.max(N,g.y+g.height);Number.isFinite(w)||(w=0,T=0,x=400,N=200);let X=[],Y=new Set;for(let g of i.forwardEdges){let S=l(g.from),L=l(g.to);if(S===L)continue;let P=b.get(S),A=b.get(L);if(!P||!A||P.isContainer&&!P.collapsed&&k.get(L)===S||A.isContainer&&!A.collapsed&&k.get(S)===L)continue;let V=`${S}\0${L}\0${g.kind}\0${g.condition??""}`;if(Y.has(V))continue;Y.add(V);let z=ve(g,P,A,s);X.push(z)}let C=fe(i.backEdges,l,b,s,{minX:w,minY:T,maxX:x,maxY:N}),D=w,G=T,F=x,B=N;for(let g of C)s==="LR"?(G=Math.min(G,g.laneCoord-24),B=Math.max(B,g.laneCoord+24),D=Math.min(D,g.spanStart-24),F=Math.max(F,g.spanEnd+24)):(D=Math.min(D,g.laneCoord-44),F=Math.max(F,g.laneCoord+44),G=Math.min(G,g.spanStart-24),B=Math.max(B,g.spanEnd+24));let H=ae-D,u=ae-G;for(let g of b.values())g.x+=H,g.y+=u;let $=[];for(let g of X){let S=b.get(g.sourceId),L=b.get(g.targetId);$.push(ve(g.edge,S,L,s))}let E=fe(i.backEdges,l,b,s,{minX:w+H,minY:T+u,maxX:x+H,maxY:N+u}),_=[],R=[];for(let g of b.values())g.isContainer&&!g.collapsed&&(c.get(g.id)?.length??0)>0?_.push(g):R.push(g);_.sort((g,S)=>g.depth-S.depth||g.id.localeCompare(S.id)),R.sort((g,S)=>g.rank-S.rank||g.order-S.order||g.id.localeCompare(S.id));let M=F+H,q=B+u,j=Math.max(480,Math.ceil(M+ae)),W=Math.max(320,Math.ceil(q+ae));return{orientation:s,width:j,height:W,bounds:{minX:0,minY:0,maxX:j,maxY:W},nodes:R,containers:_,forwardEdges:$,backEdges:E,fas:i}}function ve(o,e,t,s){if(s==="LR"){let v=e.x+e.width,k=e.y+e.height/2,h=t.x,l=t.y+t.height/2,f=Math.max(32,Math.abs(h-v)*.45),p=`M ${y(v)} ${y(k)} C ${y(v+f)} ${y(k)}, ${y(h-f)} ${y(l)}, ${y(h)} ${y(l)}`;return{id:o.id,edge:o,sourceId:e.id,targetId:t.id,kind:o.kind,path:p,labelX:y((v+h)/2),labelY:y((k+l)/2-8),condition:o.condition}}let n=e.x+e.width/2,d=e.y+e.height,i=t.x+t.width/2,c=t.y,m=Math.max(28,Math.abs(c-d)*.45),a=`M ${y(n)} ${y(d)} C ${y(n)} ${y(d+m)}, ${y(i)} ${y(c-m)}, ${y(i)} ${y(c)}`;return{id:o.id,edge:o,sourceId:e.id,targetId:t.id,kind:o.kind,path:a,labelX:y((n+i)/2+8),labelY:y((d+c)/2),condition:o.condition}}function fe(o,e,t,s,n){let d=new Map;for(let l of o){let f=e(l.from),p=e(l.to),b=t.get(f),I=t.get(p);if(!b||!I||f===p&&l.from!==l.to)continue;let w=`${f}\0${p}\0${l.id}`;d.has(w)||d.set(w,{edge:l,src:b,dst:I})}let i=[];for(let{edge:l,src:f,dst:p}of d.values()){let b=f.x+f.width/2,I=f.y+f.height/2,w=p.x+p.width/2,T=p.y+p.height/2;if(s==="LR"){let x=Math.min(b,w),N=Math.max(b,w);i.push({edge:l,src:f,dst:p,spanStart:x,spanEnd:N,spanLen:N-x,perpMid:(I+T)/2})}else{let x=Math.min(I,T),N=Math.max(I,T);i.push({edge:l,src:f,dst:p,spanStart:x,spanEnd:N,spanLen:N-x,perpMid:(b+w)/2})}}i.sort((l,f)=>Math.abs(l.spanLen-f.spanLen)>.001?l.spanLen-f.spanLen:Math.abs(l.spanStart-f.spanStart)>.001?l.spanStart-f.spanStart:l.edge.id.localeCompare(f.edge.id));let c=s==="LR"?(n.minY+n.maxY)/2:(n.minX+n.maxX)/2,m={upper:[],lower:[]},a=(l,f,p,b)=>l<b&&p<f,v=(l,f,p)=>{let b=f-re,I=p+re,w=m[l];for(let T=0;T<w.length;T++)if(!w[T].some(([N,X])=>a(b,I,N,X)))return T;return w.length},k=(l,f,p,b)=>{let I=p-re,w=b+re;for(;m[l].length<=f;)m[l].push([]);m[l][f].push([I,w])},h=[];for(let l of i){let f=l.perpMid<=c?"upper":"lower",p=f==="upper"?"lower":"upper",b=v(f,l.spanStart,l.spanEnd),I=v(p,l.spanStart,l.spanEnd),w=I<b?p:f,T=w===f?b:I;k(w,T,l.spanStart,l.spanEnd);let x=Oe+T*He,N=Math.max(1,l.edge.max_traversals),X=`${l.edge.traversal_count}/${N}`,Y=Pe(l.edge.traversal_count,N);if(s==="LR"){let C=w==="upper"?n.minY-x:n.maxY+x,D=l.src.x+l.src.width*.52,G=w==="upper"?l.src.y:l.src.y+l.src.height,F=l.dst.x+l.dst.width*.48,B=w==="upper"?l.dst.y:l.dst.y+l.dst.height,H=l.src.id===l.dst.id,u=H?l.src.x+l.src.width*.72:D,$=H?l.dst.x+l.dst.width*.28:F,E=$>=u?1:-1,_=Math.min(18,Math.abs($-u)/3,Math.abs(C-G)/2),R=C<G?-1:1,M=B>C?1:-1,q=[`M ${y(u)} ${y(G)}`,`L ${y(u)} ${y(C-R*_)}`,`Q ${y(u)} ${y(C)} ${y(u+E*_)} ${y(C)}`,`L ${y($-E*_)} ${y(C)}`,`Q ${y($)} ${y(C)} ${y($)} ${y(C+M*_)}`,`L ${y($)} ${y(B)}`].join(" ");h.push({id:l.edge.id,edge:l.edge,sourceId:l.src.id,targetId:l.dst.id,corridor:w,laneIndex:T,laneCoord:y(C),spanStart:y(Math.min(u,$)),spanEnd:y(Math.max(u,$)),path:q,badgeX:y((u+$)/2),badgeY:y(C),badgeText:X,severity:Y})}else{let C=w==="upper"?n.maxX+x:n.minX-x,D=w==="upper"?l.src.x+l.src.width:l.src.x,G=l.src.y+l.src.height*.52,F=w==="upper"?l.dst.x+l.dst.width:l.dst.x,B=l.dst.y+l.dst.height*.48,H=l.src.id===l.dst.id,u=H?l.src.y+l.src.height*.72:G,$=H?l.dst.y+l.dst.height*.28:B,E=$>=u?1:-1,_=C>D?1:-1,R=F>C?1:-1,M=Math.min(18,Math.abs($-u)/3,Math.abs(C-D)/2),q=[`M ${y(D)} ${y(u)}`,`L ${y(C-_*M)} ${y(u)}`,`Q ${y(C)} ${y(u)} ${y(C)} ${y(u+E*M)}`,`L ${y(C)} ${y($-E*M)}`,`Q ${y(C)} ${y($)} ${y(C+R*M)} ${y($)}`,`L ${y(F)} ${y($)}`].join(" ");h.push({id:l.edge.id,edge:l.edge,sourceId:l.src.id,targetId:l.dst.id,corridor:w,laneIndex:T,laneCoord:y(C),spanStart:y(Math.min(u,$)),spanEnd:y(Math.max(u,$)),path:q,badgeX:y(C),badgeY:y((u+$)/2),badgeText:X,severity:Y})}}return h}function ke(o,e,t){let s=new Set,n=new Set,d=new Set,i=new Set;if(!o)return{selectedNodeId:null,highlightedNodeIds:s,highlightedEdgeIds:n,cycleNodeIds:d,cycleEdgeIds:i};let c=ye(e,t);s.add(o);let m=new Map,a=new Map;for(let h of c.forwardEdges){let l=m.get(h.to)??[];l.push(h),m.set(h.to,l);let f=a.get(h.from)??[];f.push(h),a.set(h.from,f)}let v=[o],k=new Set([o]);for(;v.length>0;){let h=v.shift();for(let l of m.get(h)??[])n.add(l.id),k.has(l.from)||(k.add(l.from),s.add(l.from),v.push(l.from))}for(let h of c.backEdges){let l=be(h.to,a),f=be(h.from,m),p=new Set;for(let b of l)f.has(b)&&p.add(b);if(p.add(h.from),p.add(h.to),p.has(o)){i.add(h.id),n.add(h.id);for(let b of p)d.add(b),s.add(b);for(let b of c.forwardEdges)p.has(b.from)&&p.has(b.to)&&(i.add(b.id),n.add(b.id))}}return{selectedNodeId:o,highlightedNodeIds:s,highlightedEdgeIds:n,cycleNodeIds:d,cycleEdgeIds:i}}function be(o,e){let t=new Set([o]),s=[o];for(;s.length>0;){let n=s.shift();for(let d of e.get(n)??[]){let i=d.from===n?d.to:d.from;t.has(i)||(t.add(i),s.push(i))}}return t}function y(o){return Math.round(o*100)/100}var Fe=["run.created","run.status_changed","run.paused","run.resumed","run.completed","run.failed","run.aborted","run.rolled_back","graph.expanded","graph.patched","node.ready","node.claimed","node.progress","node.completed","node.failed","node.blocked","node.skipped","node.overridden","lease.expired","edge.traversed","cycle.reopened","cycle.budget_exhausted","gate.opened","gate.resolved","checkpoint.created"],oe=class{runId=null;lastSeq=0;source=null;reconnectTimer=null;attempt=0;disposed=!1;callbacks;constructor(e){this.callbacks=e}connect(e,t=0){this.disconnect(),this.disposed=!1,this.runId=e,this.lastSeq=Math.max(0,t),this.attempt=0,this.openStream("connecting")}getLastSeq(){return this.lastSeq}disconnect(){this.disposed=!0,this.clearReconnectTimer(),this.source&&(this.source.close(),this.source=null),this.runId=null,this.callbacks.onStateChange("disconnected")}clearReconnectTimer(){this.reconnectTimer!==null&&(window.clearTimeout(this.reconnectTimer),this.reconnectTimer=null)}openStream(e){if(this.disposed||!this.runId)return;this.clearReconnectTimer(),this.source&&(this.source.close(),this.source=null),this.callbacks.onStateChange(e);let t=this.lastSeq>0?`?after_seq=${this.lastSeq}`:"",s=`/api/runs/${encodeURIComponent(this.runId)}/stream${t}`,n=new EventSource(s);this.source=n;let d=i=>{if(this.disposed||this.source!==n||!i.data)return;let c;try{c=JSON.parse(i.data)}catch{return}let m=Number.parseInt(i.lastEventId,10),a=Number.isFinite(c.seq)?c.seq:Number.isFinite(m)?m:0;a>0&&a<=this.lastSeq||(a>this.lastSeq&&(this.lastSeq=a),this.callbacks.onEvent(c))};n.onopen=()=>{this.disposed||this.source!==n||(this.attempt=0,this.callbacks.onStateChange("connected"))},n.onmessage=d;for(let i of Fe)n.addEventListener(i,d);n.onerror=()=>{if(this.disposed||this.source!==n)return;n.close(),this.source=null,this.callbacks.onStateChange("reconnecting");let i=Math.min(1e3*2**Math.min(this.attempt,4),1e4);this.attempt+=1,this.reconnectTimer=window.setTimeout(()=>{this.reconnectTimer=null,this.openStream("reconnecting")},i)}}};var Be=["pending","ready","in_progress","blocked","passed","failed","skipped"];var he=class{root;api;stream;runs=[];activeRunId=null;runStatus=null;runState=null;events=[];checkpoints=[];selectedNodeDetail=null;inspectedCheckpoint=null;diffCheckpointA="";diffCheckpointB="";diffDetailA=null;diffDetailB=null;streamState="disconnected";orientation="LR";collapsedSubgraphs=new Set;selectedNodeId=null;selectedAttempt=null;selectedGateId=null;pendingGateIdFromUrl=null;drawerOpen=!0;drawerTab="node";sidebarOpen=!1;tokenModalOpen=!1;rollbackModal=null;searchQuery="";statusFilter="all";agentFilter="";compartmentFilter="";eventTypeFilter="";eventNodeFilter="";eventSearchQuery="";gateOperatorName="operator";gateComment="";gateExtraBudget="0";checkpointLabelDraft="";budgetBumpAmount="1";budgetBumpEdgeId="";layout=null;viewport={x:24,y:24,scale:1};hasFittedCurrentRun=!1;isPanning=!1;panStartX=0;panStartY=0;panOrigX=0;panOrigY=0;traversingEdges=new Map;refreshTimer=null;toasts=[];nextToastId=1;busyAction=!1;constructor(e){this.root=e;let t=ge(window.location,window.sessionStorage,window.history);this.activeRunId=t.initialRunId,this.pendingGateIdFromUrl=t.initialGateId,this.api=new ie({token:t.token}),this.stream=new oe({onEvent:s=>this.handleStreamEvent(s),onStateChange:s=>{this.streamState=s,this.renderHeaderStatusOnly()}}),this.bindGlobalTimers(),this.renderShell(),this.bootstrap()}bindGlobalTimers(){window.setInterval(()=>{let e=document.querySelectorAll("[data-lease-expires]");for(let t of e){let s=t.dataset.leaseExpires;s&&(t.textContent=we(s))}},1e3),window.setInterval(()=>{let e=Date.now(),t=!1;for(let[s,n]of this.traversingEdges)n<=e&&(this.traversingEdges.delete(s),t=!0);t&&this.renderCanvas()},600)}async bootstrap(){await this.loadRuns(),!this.activeRunId&&this.runs.length>0&&(this.activeRunId=this.runs[0].run_id),this.activeRunId?await this.selectRun(this.activeRunId,{pushUrl:!1}):this.renderAll()}async loadRuns(){try{let e=await this.api.listRuns();this.runs=e.runs??[]}catch(e){this.showError(e,"Failed to load runs")}}async selectRun(e,t){if(this.activeRunId=e,this.selectedNodeId=null,this.selectedNodeDetail=null,this.selectedAttempt=null,this.inspectedCheckpoint=null,this.diffCheckpointA="",this.diffCheckpointB="",this.diffDetailA=null,this.diffDetailB=null,this.collapsedSubgraphs.clear(),this.hasFittedCurrentRun=!1,this.events=[],t?.pushUrl!==!1){let n=`/runs/${encodeURIComponent(e)}`;window.location.pathname!==n&&window.history.replaceState(null,"",n)}this.stream.disconnect(),await this.refreshActiveRun({initialLoad:!0});let s=this.events.reduce((n,d)=>Math.max(n,d.seq),0);this.stream.connect(e,s)}async refreshActiveRun(e){let t=this.activeRunId;if(t)try{let[s,n,d,i]=await Promise.all([this.api.getRun(t),this.api.getRunState(t).catch(()=>null),this.api.getEvents(t,{limit:300}),this.api.listCheckpoints(t)]);if(this.activeRunId!==t)return;this.runStatus=s,this.runState=n,this.events=d.events??[],this.checkpoints=i.checkpoints??[];let c=this.runs.findIndex(m=>m.run_id===t);if(c>=0?this.runs[c]={...this.runs[c],status:s.status,revision:s.revision,counts:s.counts,open_gate_count:s.open_gates?.length??0}:await this.loadRuns(),this.pendingGateIdFromUrl){let m=(s.open_gates??[]).find(a=>a.gate_id===this.pendingGateIdFromUrl);m&&(this.selectedGateId=m.gate_id,this.drawerOpen=!0,this.drawerTab="gate"),this.pendingGateIdFromUrl=null}else this.selectedGateId&&!(s.open_gates??[]).some(m=>m.gate_id===this.selectedGateId)&&(this.selectedGateId=s.open_gates?.[0]?.gate_id??null);this.selectedNodeId&&((s.nodes??[]).some(a=>a.id===this.selectedNodeId)?this.selectedNodeDetail=await this.api.getNodeDetail(t,this.selectedNodeId).catch(()=>null):(this.selectedNodeId=null,this.selectedNodeDetail=null)),this.recomputeLayout(),e?.initialLoad&&!this.hasFittedCurrentRun?(this.renderAll(),this.fitToScreen(),this.hasFittedCurrentRun=!0):this.renderAll()}catch(s){this.showError(s,`Failed to load run ${t}`)}}handleStreamEvent(e){this.events.some(t=>t.seq===e.seq)||(this.events.push(e),this.events.length>500&&(this.events=this.events.slice(-500))),(e.event_type==="edge.traversed"||e.event_type==="cycle.reopened"||e.event_type==="cycle.budget_exhausted")&&e.edge_id&&this.traversingEdges.set(e.edge_id,Date.now()+3600),this.refreshTimer!==null&&window.clearTimeout(this.refreshTimer),this.refreshTimer=window.setTimeout(()=>{this.refreshTimer=null,this.refreshActiveRun()},120)}recomputeLayout(){if(!this.runStatus){this.layout=null;return}this.layout=$e(this.runStatus.nodes??[],this.runStatus.edges??[],{orientation:this.orientation,collapsedSubgraphs:this.collapsedSubgraphs})}async selectNode(e){this.selectedNodeId=e,this.selectedAttempt=null,this.budgetBumpEdgeId="",this.drawerOpen=!0;let t=(this.runStatus?.nodes??[]).find(n=>n.id===e),s=(this.runStatus?.open_gates??[]).find(n=>n.node_id===e);if(t?.kind==="gate"&&s?(this.selectedGateId=s.gate_id,this.drawerTab="gate"):this.drawerTab="node",this.renderCanvas(),this.renderDrawer(),this.activeRunId)try{let n=await this.api.getNodeDetail(this.activeRunId,e);this.selectedNodeId===e&&(this.selectedNodeDetail=n,n.attempts.length>0&&(this.selectedAttempt=n.attempts[n.attempts.length-1].attempt),this.renderDrawer())}catch(n){this.showError(n,`Failed to load node ${e}`)}}clearSelection(){this.selectedNodeId&&(this.selectedNodeId=null,this.selectedNodeDetail=null,this.selectedAttempt=null,this.renderCanvas(),this.renderDrawer())}ensureTokenOrPrompt(){return this.api.hasToken()?!0:(this.tokenModalOpen=!0,this.renderModal(),this.toast("info","Enter the hub X-Organon-Token (or open via the launch URL ?token=...) to run operator controls."),!1)}async handleTogglePause(){if(!(!this.activeRunId||!this.runStatus||this.busyAction)&&this.ensureTokenOrPrompt()){this.busyAction=!0;try{this.runStatus.status==="paused"?(await this.api.resumeRun(this.activeRunId,this.gateOperatorName||"operator"),this.toast("success","Run resumed.")):(await this.api.pauseRun(this.activeRunId,this.gateOperatorName||"operator","Paused from live visualizer"),this.toast("success","Run paused.")),await this.refreshActiveRun()}catch(e){this.showError(e,"Pause/resume failed")}finally{this.busyAction=!1}}}async handleCreateCheckpoint(e){if(!this.activeRunId||this.busyAction||!this.ensureTokenOrPrompt())return;let t=(e??this.checkpointLabelDraft).trim()||`manual-${new Date().toISOString().replace(/[:.]/g,"-").slice(0,19)}`;this.busyAction=!0;try{let s=await this.api.createCheckpoint(this.activeRunId,t);this.checkpointLabelDraft="",this.toast("success",`Checkpoint "${s.label}" created at seq #${s.event_seq}.`),await this.refreshActiveRun()}catch(s){this.showError(s,"Create checkpoint failed")}finally{this.busyAction=!1}}async handleResolveGate(e,t){if(!this.activeRunId||this.busyAction||!this.ensureTokenOrPrompt())return;let s=this.gateOperatorName.trim()||"operator",n=Math.max(0,Number.parseInt(this.gateExtraBudget,10)||0);this.busyAction=!0;try{let d=await this.api.resolveGate(this.activeRunId,e,{decision:t,resolved_by:s,comment:this.gateComment.trim()||void 0,extra_cycle_budget:n>0?n:void 0});this.gateComment="",this.gateExtraBudget="0",this.toast("success",`Gate ${d.gate_id} resolved: ${d.status}.`),await this.refreshActiveRun()}catch(d){this.showError(d,"Gate resolution failed")}finally{this.busyAction=!1}}async handleNodeOverride(e,t){if(!this.activeRunId||this.busyAction||!this.ensureTokenOrPrompt())return;let s=Math.max(1,Number.parseInt(this.budgetBumpAmount,10)||1);this.busyAction=!0;try{await this.api.overrideNode(this.activeRunId,e,{action:t,actor:this.gateOperatorName.trim()||"operator",reason:`Operator ${t} via live visualizer`,edge_id:t==="bump_budget"&&this.budgetBumpEdgeId?this.budgetBumpEdgeId:void 0,extra_budget:t==="bump_budget"?s:void 0});let n={retry:`Retried node ${e}.`,release_lease:`Force-released lease on ${e}.`,bump_budget:`Increased cycle budget by +${s} on ${e}.`};this.toast("success",n[t]),await this.refreshActiveRun()}catch(n){this.showError(n,`Override (${t}) failed`)}finally{this.busyAction=!1}}async handleConfirmRollback(){if(!(!this.activeRunId||!this.rollbackModal||this.rollbackModal.submitting)&&this.ensureTokenOrPrompt()){this.rollbackModal.submitting=!0,this.renderModal();try{let{checkpoint:e,mode:t,reason:s}=this.rollbackModal,n=await this.api.rollbackRun(this.activeRunId,{checkpoint_id:e.checkpoint_id,mode:t,reason:s.trim()||`Rollback to ${e.label} from live visualizer`});this.rollbackModal=null,this.renderModal(),t==="fork"&&n.restored_run_id!==this.activeRunId?(this.toast("success",`Forked run ${n.restored_run_id} from ${e.label}.`),await this.loadRuns(),await this.selectRun(n.restored_run_id)):(this.toast("success",`Rolled back run to seq #${n.restored_to_seq} (rev ${n.new_revision}).`),await this.refreshActiveRun())}catch(e){this.rollbackModal&&(this.rollbackModal.submitting=!1,this.renderModal()),this.showError(e,"Rollback failed")}}}async inspectCheckpoint(e){if(this.activeRunId)try{this.inspectedCheckpoint=await this.api.getCheckpointDetail(this.activeRunId,e),this.renderDrawer()}catch(t){this.showError(t,"Failed to load checkpoint snapshot")}}async loadCheckpointDiff(){if(!this.activeRunId||!this.diffCheckpointA){this.diffDetailA=null,this.diffDetailB=null,this.renderDrawer();return}try{this.diffDetailA=await this.api.getCheckpointDetail(this.activeRunId,this.diffCheckpointA),this.diffCheckpointB&&this.diffCheckpointB!=="__live__"?this.diffDetailB=await this.api.getCheckpointDetail(this.activeRunId,this.diffCheckpointB):this.diffDetailB=null,this.renderDrawer()}catch(e){this.showError(e,"Failed to diff checkpoints")}}fitToScreen(){let e=this.root.querySelector("#canvas-stage");if(!e||!this.layout)return;let t=e.getBoundingClientRect();if(t.width<=0||t.height<=0)return;let s=(t.width-48)/Math.max(1,this.layout.width),n=(t.height-48)/Math.max(1,this.layout.height),d=pe(Math.min(s,n,1.15),.25,1.5),i=(t.width-this.layout.width*d)/2,c=(t.height-this.layout.height*d)/2;this.viewport={x:i,y:c,scale:d},this.applyViewportTransform()}zoomBy(e,t,s){let n=this.root.querySelector("#canvas-stage");if(!n)return;let d=n.getBoundingClientRect(),i=t??d.width/2,c=s??d.height/2,m=this.viewport.scale,a=pe(m*e,.2,2.5),v=a/m;this.viewport={scale:a,x:i-(i-this.viewport.x)*v,y:c-(c-this.viewport.y)*v},this.applyViewportTransform()}applyViewportTransform(){let e=this.root.querySelector("#graph-viewport-group");e&&e.setAttribute("transform",`translate(${this.viewport.x.toFixed(1)}, ${this.viewport.y.toFixed(1)}) scale(${this.viewport.scale.toFixed(3)})`);let t=this.root.querySelector("#zoom-level-label");t&&(t.textContent=`${Math.round(this.viewport.scale*100)}%`),this.renderMinimap()}renderShell(){this.root.innerHTML=`
      <header id="topbar" class="topbar"></header>
      <div id="gate-banner-slot"></div>
      <div id="toolbar" class="toolbar"></div>
      <div class="workspace-body">
        <aside id="runs-sidebar" class="runs-sidebar hidden"></aside>
        <main id="canvas-stage" class="canvas-stage"></main>
        <aside id="inspector-drawer" class="drawer"></aside>
      </div>
      <div id="modal-slot"></div>
      <div id="toast-stack" class="toast-stack"></div>
    `,this.bindCanvasInteractions()}renderAll(){this.renderHeader(),this.renderGateBanner(),this.renderToolbar(),this.renderRunsSidebar(),this.renderCanvas(),this.renderDrawer(),this.renderModal(),this.renderToasts()}renderHeaderStatusOnly(){let e=this.root.querySelector("#sse-status-pill");if(!e)return;let{cls:t,label:s}=Se(this.streamState);e.className=`pill ${t}`,e.innerHTML=`<span class="pill-dot"></span>${r(s)}`}renderHeader(){let e=this.root.querySelector("#topbar");if(!e)return;let t=this.runStatus,s=Se(this.streamState),n=t?.status==="paused",d=t?.status==="completed"||t?.status==="failed"||t?.status==="aborted",i=this.runs.map(c=>{let m=c.run_id===this.activeRunId?"selected":"",a=c.counts?.passed??0,v=Object.values(c.counts??{}).reduce((k,h)=>k+h,0);return`<option value="${r(c.run_id)}" ${m}>${r(c.title)} (${r(c.status)} \xB7 ${a}/${v})</option>`}).join("");e.innerHTML=`
      <div class="topbar-left">
        <button id="btn-toggle-sidebar" class="btn btn-sm ${this.sidebarOpen?"btn-active":""}" title="Toggle Runs Sidebar">\u2630 Runs</button>
        <div class="brand">
          <span class="brand-mark">\u03A9</span>
          <span>Organon</span>
        </div>
        <select id="run-selector" class="run-select" aria-label="Select work-graph run">
          ${this.runs.length>0?i:'<option value="">No runs yet</option>'}
        </select>
        ${t?`<span class="pill ${xe(t.status)}"><span class="pill-dot"></span>${r(t.status)}</span>`:""}
        ${t?`<span class="pill pill-slate mono">rev ${t.revision}</span>`:""}
      </div>

      <div class="topbar-right">
        <span id="sse-status-pill" class="pill ${s.cls}"><span class="pill-dot"></span>${r(s.label)}</span>
        <button id="btn-token-auth" class="btn btn-sm ${this.api.hasToken()?"":"btn-warn"}" title="Operator CSRF Token">
          ${this.api.hasToken()?"\u{1F511} Auth OK":"\u26A0 Set Token"}
        </button>
        ${t?`
          <button id="btn-pause-resume" class="btn btn-sm ${n?"btn-success":"btn-warn"}" ${d?"disabled":""}>
            ${n?"\u25B6 Resume Run":"\u23F8 Pause Run"}
          </button>
          <button id="btn-quick-checkpoint" class="btn btn-sm btn-primary" title="Create manual checkpoint">
            \u25C9 Checkpoint
          </button>
        `:""}
        <button id="btn-open-state" class="btn btn-sm ${this.drawerOpen&&this.drawerTab==="state"?"btn-active":""}">State</button>
        <button id="btn-open-timeline" class="btn btn-sm ${this.drawerOpen&&this.drawerTab==="timeline"?"btn-active":""}">Timeline</button>
        <button id="btn-refresh-runs" class="btn btn-sm" title="Refresh runs & snapshot">\u21BB</button>
      </div>
    `,e.querySelector("#btn-toggle-sidebar")?.addEventListener("click",()=>{this.sidebarOpen=!this.sidebarOpen,this.renderRunsSidebar(),this.renderHeader()}),e.querySelector("#run-selector")?.addEventListener("change",c=>{let m=c.target.value;m&&this.selectRun(m)}),e.querySelector("#btn-token-auth")?.addEventListener("click",()=>{this.tokenModalOpen=!0,this.renderModal()}),e.querySelector("#btn-pause-resume")?.addEventListener("click",()=>{this.handleTogglePause()}),e.querySelector("#btn-quick-checkpoint")?.addEventListener("click",()=>{this.handleCreateCheckpoint()}),e.querySelector("#btn-open-state")?.addEventListener("click",()=>{this.drawerOpen=!0,this.drawerTab="state",this.renderHeader(),this.renderDrawer()}),e.querySelector("#btn-open-timeline")?.addEventListener("click",()=>{this.drawerOpen=!0,this.drawerTab="timeline",this.renderHeader(),this.renderDrawer()}),e.querySelector("#btn-refresh-runs")?.addEventListener("click",()=>{this.loadRuns().then(()=>this.refreshActiveRun())})}renderGateBanner(){let e=this.root.querySelector("#gate-banner-slot");if(!e)return;let t=this.runStatus?.open_gates??[];if(t.length===0){e.innerHTML="";return}let s=t[0];e.innerHTML=`
      <div class="gate-banner" role="alert">
        <div class="gate-banner-info">
          <span class="pill pill-amber">\u2B21 ${t.length} OPEN HITL GATE${t.length>1?"S":""}</span>
          <strong class="mono">${r(s.node_id)}</strong>
          <span class="gate-banner-prompt">${r(s.prompt)}</span>
        </div>
        <div class="toolbar-group">
          <button id="btn-banner-open-gate" class="btn btn-sm btn-warn">Review &amp; Resolve Gate \u2192</button>
        </div>
      </div>
    `,e.querySelector("#btn-banner-open-gate")?.addEventListener("click",()=>{this.selectedGateId=s.gate_id,this.drawerOpen=!0,this.drawerTab="gate",this.renderDrawer()})}renderToolbar(){let e=this.root.querySelector("#toolbar");if(!e)return;let t=this.runStatus?.nodes??[],s=Array.from(new Set(t.map(a=>a.assigned_agent).filter(a=>!!a))).sort(),n=Array.from(new Set(t.map(a=>a.compartment).filter(a=>!!a))).sort(),d=t.filter(a=>a.kind==="subgraph"||t.some(v=>v.parent_node_id===a.id)).map(a=>a.id),i=this.runStatus?.active_cycles??[],c=[`<button class="chip ${this.statusFilter==="all"?"active":""}" data-status-chip="all">All (${t.length})</button>`,...Be.map(a=>{let v=this.runStatus?.counts?.[a]??0;return`<button class="chip ${this.statusFilter===a?"active":""}" data-status-chip="${a}">${a} (${v})</button>`})].join("");e.innerHTML=`
      <div class="toolbar-group">
        <input id="filter-search" class="input" type="search" placeholder="Search node, agent, compartment\u2026" value="${r(this.searchQuery)}" style="width: 210px;" />
        <div class="filter-chips">${c}</div>
      </div>
      <div class="toolbar-group">
        <select id="filter-agent" class="select" aria-label="Filter by agent">
          <option value="">All agents</option>
          ${s.map(a=>`<option value="${r(a)}" ${this.agentFilter===a?"selected":""}>Agent: ${r(a)}</option>`).join("")}
        </select>
        <select id="filter-compartment" class="select" aria-label="Filter by compartment">
          <option value="">All compartments</option>
          ${n.map(a=>`<option value="${r(a)}" ${this.compartmentFilter===a?"selected":""}>Comp: ${r(a)}</option>`).join("")}
        </select>
        <button id="btn-orientation" class="btn btn-sm" title="Toggle graph orientation">
          Layout: ${this.orientation==="LR"?"LR \u2192":"TB \u2193"}
        </button>
        ${d.length>0?`
          <button id="btn-collapse-all" class="btn btn-sm">Collapse Subgraphs</button>
          <button id="btn-expand-all" class="btn btn-sm">Expand All</button>
        `:""}
        ${i.length>0?`<span class="pill pill-blue mono" title="Bounded cyclic back-edges">\u21BB ${i.length} cycle${i.length>1?"s":""}</span>`:""}
      </div>
    `;let m=e.querySelector("#filter-search");m?.addEventListener("input",()=>{this.searchQuery=m.value,this.renderCanvas()}),e.querySelectorAll("[data-status-chip]").forEach(a=>{a.addEventListener("click",()=>{let v=a.dataset.statusChip;this.statusFilter=v,this.renderToolbar(),this.renderCanvas()})}),e.querySelector("#filter-agent")?.addEventListener("change",a=>{this.agentFilter=a.target.value,this.renderCanvas()}),e.querySelector("#filter-compartment")?.addEventListener("change",a=>{this.compartmentFilter=a.target.value,this.renderCanvas()}),e.querySelector("#btn-orientation")?.addEventListener("click",()=>{this.orientation=this.orientation==="LR"?"TB":"LR",this.recomputeLayout(),this.renderToolbar(),this.renderCanvas(),this.fitToScreen()}),e.querySelector("#btn-collapse-all")?.addEventListener("click",()=>{for(let a of d)this.collapsedSubgraphs.add(a);this.recomputeLayout(),this.renderCanvas(),this.fitToScreen()}),e.querySelector("#btn-expand-all")?.addEventListener("click",()=>{this.collapsedSubgraphs.clear(),this.recomputeLayout(),this.renderCanvas(),this.fitToScreen()})}renderRunsSidebar(){let e=this.root.querySelector("#runs-sidebar");if(!e||(e.classList.toggle("hidden",!this.sidebarOpen),!this.sidebarOpen))return;let t=this.runs.map(s=>{let n=s.run_id===this.activeRunId?"active":"",d=s.counts?.passed??0,i=Object.values(s.counts??{}).reduce((c,m)=>c+m,0);return`
          <button class="run-card ${n}" data-run-card="${r(s.run_id)}">
            <div class="run-card-title">${r(s.title)}</div>
            <div class="run-card-meta">
              <span class="pill ${xe(s.status)}">${r(s.status)}</span>
              <span class="mono">${d}/${i}</span>
            </div>
            <div class="run-card-meta" style="margin-top:4px;">
              <span class="mono">${r(s.run_id)}</span>
              ${s.open_gate_count>0?`<span class="pill pill-amber">${s.open_gate_count} gate</span>`:""}
            </div>
          </button>
        `}).join("");e.innerHTML=`
      <div class="sidebar-header">
        <span>Work-Graph Runs (${this.runs.length})</span>
        <button id="btn-close-sidebar" class="btn btn-sm">\u2715</button>
      </div>
      <div class="runs-list">
        ${t||'<div style="padding:12px;color:var(--text-muted);">No runs recorded yet.</div>'}
      </div>
    `,e.querySelector("#btn-close-sidebar")?.addEventListener("click",()=>{this.sidebarOpen=!1,this.renderRunsSidebar(),this.renderHeader()}),e.querySelectorAll("[data-run-card]").forEach(s=>{s.addEventListener("click",()=>{let n=s.dataset.runCard;n&&this.selectRun(n)})})}bindCanvasInteractions(){let e=this.root.querySelector("#canvas-stage");if(!e)return;e.addEventListener("pointerdown",s=>{let n=s.target;!n||n.closest(".node-group")||n.closest(".subgraph-toggle-btn")||n.closest(".cycle-badge")||n.closest(".canvas-controls")||n.closest(".minimap-card")||n.closest(".canvas-hud-top")||(this.isPanning=!0,this.panStartX=s.clientX,this.panStartY=s.clientY,this.panOrigX=this.viewport.x,this.panOrigY=this.viewport.y,e.classList.add("panning"),e.setPointerCapture(s.pointerId))}),e.addEventListener("pointermove",s=>{this.isPanning&&(this.viewport.x=this.panOrigX+(s.clientX-this.panStartX),this.viewport.y=this.panOrigY+(s.clientY-this.panStartY),this.applyViewportTransform())});let t=()=>{this.isPanning&&(this.isPanning=!1,e.classList.remove("panning"))};e.addEventListener("pointerup",t),e.addEventListener("pointercancel",t),e.addEventListener("wheel",s=>{s.preventDefault();let n=e.getBoundingClientRect(),d=s.deltaY<0?1.12:1/1.12;this.zoomBy(d,s.clientX-n.left,s.clientY-n.top)},{passive:!1}),e.addEventListener("dblclick",s=>{let n=s.target;!n||n.closest(".node-group")||n.closest(".canvas-controls")||this.clearSelection()})}nodeMatchesFilters(e){if(this.statusFilter!=="all"&&e.status!==this.statusFilter||this.agentFilter&&e.assigned_agent!==this.agentFilter||this.compartmentFilter&&e.compartment!==this.compartmentFilter)return!1;let t=this.searchQuery.trim().toLowerCase();return!(t&&![e.id,e.title,e.kind,e.status,e.assigned_agent??"",e.compartment??""].join(" ").toLowerCase().includes(t))}renderCanvas(){let e=this.root.querySelector("#canvas-stage");if(!e)return;if(!this.runStatus||!this.layout){e.innerHTML=`
        <div class="empty-stage">
          <h2>No Active Work-Graph Run</h2>
          <p>Submit a graph with <code>organon cli graph_submit</code> or MCP <code>graph_submit</code> to watch it execute live here.</p>
        </div>
      `;return}let t=this.layout,s=this.runStatus.nodes??[],n=this.runStatus.edges??[],d=ke(this.selectedNodeId,s,n),i=!!d.selectedNodeId,c=this.statusFilter!=="all"||!!this.agentFilter||!!this.compartmentFilter||!!this.searchQuery.trim(),m=t.containers.map(f=>this.renderSubgraphContainerSvg(f,i,d.highlightedNodeIds)).join(""),a=t.forwardEdges.map(f=>this.renderForwardEdgeSvg(f,i,d)).join(""),v=t.backEdges.map(f=>this.renderBackEdgeSvg(f,i,d)).join(""),k=t.nodes.map(f=>this.renderNodeSvg(f,i,d,c&&!this.nodeMatchesFilters(f.node))).join(""),h=this.runStatus.counts?.passed??0,l=s.length;e.innerHTML=`
      <svg id="graph-svg" class="graph-svg" role="img" aria-label="Organon cyclic work graph">
        <defs>
          <marker id="arrow-forward" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#64748b" />
          </marker>
          <marker id="arrow-pass" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#10b981" />
          </marker>
          <marker id="arrow-cond" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#38bdf8" />
          </marker>
          <marker id="arrow-back-muted" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#64748b" />
          </marker>
          <marker id="arrow-back-active" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#3b82f6" />
          </marker>
          <marker id="arrow-back-warn" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#f59e0b" />
          </marker>
          <marker id="arrow-back-exhausted" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9 5 L 0 8.8 z" fill="#ef4444" />
          </marker>
        </defs>
        <g id="graph-viewport-group" transform="translate(${this.viewport.x.toFixed(1)}, ${this.viewport.y.toFixed(1)}) scale(${this.viewport.scale.toFixed(3)})">
          <g class="layer-containers">${m}</g>
          <g class="layer-forward-edges">${a}</g>
          <g class="layer-back-edges">${v}</g>
          <g class="layer-nodes">${k}</g>
        </g>
      </svg>

      <div class="canvas-hud-top">
        <div class="hud-badge">
          <strong>${r(this.runStatus.title)}</strong>
          <span class="mono">${h}/${l} passed</span>
          <span class="mono">steps ${this.runStatus.total_steps}/${this.runStatus.max_total_steps}</span>
        </div>
        ${i?`<button id="btn-clear-highlight" class="btn btn-sm">Clear Selection (${r(this.selectedNodeId??"")}) \u2715</button>`:""}
      </div>

      <div class="canvas-controls">
        <button id="btn-zoom-out" class="btn btn-sm" title="Zoom Out">\u2212</button>
        <span id="zoom-level-label" class="mono" style="padding:0 6px;font-size:11.5px;color:var(--text-secondary);">${Math.round(this.viewport.scale*100)}%</span>
        <button id="btn-zoom-in" class="btn btn-sm" title="Zoom In">+</button>
        <button id="btn-fit-screen" class="btn btn-sm" title="Fit Graph to Screen">Fit</button>
      </div>

      <div class="minimap-card" title="Click to pan">
        <svg id="minimap-svg" class="minimap-svg"></svg>
      </div>
    `,e.querySelectorAll("[data-node-id]").forEach(f=>{f.addEventListener("click",p=>{p.stopPropagation();let b=f.dataset.nodeId;b&&this.selectNode(b)})}),e.querySelectorAll("[data-toggle-subgraph]").forEach(f=>{f.addEventListener("click",p=>{p.stopPropagation();let b=f.dataset.toggleSubgraph;b&&(this.collapsedSubgraphs.has(b)?this.collapsedSubgraphs.delete(b):this.collapsedSubgraphs.add(b),this.recomputeLayout(),this.renderCanvas())})}),e.querySelectorAll("[data-back-edge-source]").forEach(f=>{f.addEventListener("click",p=>{p.stopPropagation();let b=f.dataset.backEdgeSource;b&&this.selectNode(b)})}),e.querySelector("#btn-zoom-in")?.addEventListener("click",()=>this.zoomBy(1.2)),e.querySelector("#btn-zoom-out")?.addEventListener("click",()=>this.zoomBy(1/1.2)),e.querySelector("#btn-fit-screen")?.addEventListener("click",()=>this.fitToScreen()),e.querySelector("#btn-clear-highlight")?.addEventListener("click",()=>this.clearSelection()),this.renderMinimap()}renderSubgraphContainerSvg(e,t,s){let n=this.selectedNodeId===e.id,d=t&&!s.has(e.id)&&!n,i=e.progress?`${e.progress.passed}/${e.progress.total} passed`:e.node.status;return`
      <g class="subgraph-container ${n?"selected":""} ${d?"dimmed":""}" data-node-id="${r(e.id)}">
        <rect class="subgraph-rect" x="${e.x}" y="${e.y}" width="${e.width}" height="${e.height}" rx="12" ry="12" />
        <rect class="subgraph-header-bg" x="${e.x+1}" y="${e.y+1}" width="${e.width-2}" height="34" rx="11" ry="11" />
        <text class="node-title" x="${e.x+14}" y="${e.y+22}">${r(ee(e.node.title,34))}</text>
        <text class="node-sub" x="${e.x+e.width-102}" y="${e.y+22}" text-anchor="end">${r(i)}</text>
        <g class="subgraph-toggle-btn" data-toggle-subgraph="${r(e.id)}" transform="translate(${e.x+e.width-88}, ${e.y+7})">
          <rect x="0" y="0" width="76" height="22" rx="5" ry="5" />
          <text x="38" y="14.5" text-anchor="middle" fill="#cbd5e1" font-size="10.5" font-weight="600">\u2212 Collapse</text>
        </g>
      </g>
    `}renderForwardEdgeSvg(e,t,s){let n=s.cycleEdgeIds.has(e.id),d=s.highlightedEdgeIds.has(e.id),i=t&&!d,c=e.kind==="on_pass"?"url(#arrow-pass)":e.kind==="conditional"?"url(#arrow-cond)":"url(#arrow-forward)";return`
      <g>
        <path
          class="edge-forward edge-${r(e.kind)} ${n?"cycle-highlighted":d?"highlighted":""} ${i?"dimmed":""}"
          d="${e.path}"
          marker-end="${c}"
        />
        ${e.condition?`<text class="edge-cond-label" x="${e.labelX}" y="${e.labelY}" text-anchor="middle">${r(ee(e.condition,24))}</text>`:""}
      </g>
    `}renderBackEdgeSvg(e,t,s){let n=s.cycleEdgeIds.has(e.id),d=s.highlightedEdgeIds.has(e.id),i=t&&!d,c=this.traversingEdges.has(e.id),m=Math.max(46,e.badgeText.length*7.5+16),a=20;return`
      <g class="back-edge-group">
        <path
          class="edge-back severity-${e.severity} ${n?"cycle-highlighted":d?"highlighted":""} ${i?"dimmed":""} ${c?"traversing":""}"
          d="${e.path}"
          marker-end="url(#arrow-back-${e.severity})"
        />
        <g
          class="cycle-badge severity-${e.severity}"
          data-back-edge-source="${r(e.sourceId)}"
          transform="translate(${e.badgeX-m/2}, ${e.badgeY-a/2})"
        >
          <title>Back-edge ${r(e.id)}: ${r(e.sourceId)} \u2192 ${r(e.targetId)} (${r(e.badgeText)})</title>
          <rect x="0" y="0" width="${m}" height="${a}" rx="10" ry="10" />
          <text x="${m/2}" y="13.5" text-anchor="middle">\u21BB ${r(e.badgeText)}</text>
        </g>
      </g>
    `}renderNodeSvg(e,t,s,n){let d=e.node,i=e.visual,c=this.selectedNodeId===e.id,m=s.cycleNodeIds.has(e.id),a=s.highlightedNodeIds.has(e.id),v=t&&!a,k=["node-group",`node-palette-${i.palette}`,i.pulse?"node-pulse":"",c?"selected":"",m&&!c?"cycle-highlighted":"",v?"dimmed":"",n?"filtered-out":""].filter(Boolean).join(" "),h=Ve(i.shape,e.x,e.y,e.width,e.height),l=i.shape==="bar",f=l?e.x+e.width/2:e.x+14,p=l?"middle":"start",b=l?13:24,I=d.kind.toUpperCase(),w=d.attempt>0?`#${d.attempt}/${d.max_retries}`:"",T=e.isContainer&&e.collapsed&&e.progress?`${e.progress.passed}/${e.progress.total} passed`:"",x=i.showProgress&&!l?`
        <rect x="${e.x+14}" y="${e.y+e.height-14}" width="${e.width-28}" height="5" rx="2.5" fill="rgba(15,23,42,0.85)" />
        <rect x="${e.x+14}" y="${e.y+e.height-14}" width="${Math.round((e.width-28)*pe(d.progress_percent,0,100)/100)}" height="5" rx="2.5" fill="#38bdf8" />
        <text class="node-sub" x="${e.x+e.width-14}" y="${e.y+e.height-19}" text-anchor="end">${d.progress_percent}%</text>
      `:"",N=d.assigned_agent&&!l?(()=>{let Y=ee(d.assigned_agent,14),C=Math.max(54,Y.length*6.2+14);return`
              <g transform="translate(${e.x+12}, ${e.y+e.height-32})">
                <rect class="node-agent-badge" x="0" y="0" width="${C}" height="16" rx="4" />
                <text class="node-agent-text" x="7" y="11">${r(Y)}</text>
              </g>
            `})():"",X=e.isContainer&&e.collapsed?`
        <g class="subgraph-toggle-btn" data-toggle-subgraph="${r(e.id)}" transform="translate(${e.x+e.width-76}, ${e.y+e.height-26})">
          <rect x="0" y="0" width="66" height="19" rx="4" />
          <text x="33" y="12.5" text-anchor="middle" fill="#67e8f9" font-size="10" font-weight="600">+ Expand</text>
        </g>
      `:"";return`
      <g class="${k}" data-node-id="${r(e.id)}">
        <title>${r(d.title)} (${r(d.id)}) \u2014 ${r(d.kind)} / ${r(d.status)}</title>
        ${h}
        <text class="node-kind-tag" x="${f}" y="${e.y+18}" text-anchor="${p}">
          ${r(I)}${d.compartment&&!l?` \xB7 ${r(ee(d.compartment,10))}`:""}
        </text>
        ${!l&&w?`<text class="node-sub" x="${e.x+e.width-14}" y="${e.y+18}" text-anchor="end">${r(w)}</text>`:""}
        <text class="node-title ${i.strikethrough?"strikethrough":""}" x="${f}" y="${e.y+38}" text-anchor="${p}">
          ${r(ee(d.title,b))}
        </text>
        <text class="node-sub" x="${f}" y="${e.y+54}" text-anchor="${p}">
          ${r(T||ee(d.id,b))}
        </text>
        ${N}
        ${x}
        ${X}
      </g>
    `}renderMinimap(){let e=this.root.querySelector("#minimap-svg"),t=this.root.querySelector("#canvas-stage");if(!e||!t||!this.layout)return;let s=this.layout,n=196,d=126,i=Math.min((n-12)/Math.max(1,s.width),(d-12)/Math.max(1,s.height)),c=(n-s.width*i)/2,m=(d-s.height*i)/2,a=[...s.containers,...s.nodes].map(p=>{let b=Qe(p.node.status);return`<rect x="${(c+p.x*i).toFixed(1)}" y="${(m+p.y*i).toFixed(1)}" width="${Math.max(3,p.width*i).toFixed(1)}" height="${Math.max(2,p.height*i).toFixed(1)}" rx="1.5" fill="${b}" opacity="${p.isContainer&&!p.collapsed?"0.3":"0.9"}" />`}).join(""),v=t.getBoundingClientRect(),k=-this.viewport.x/this.viewport.scale*i+c,h=-this.viewport.y/this.viewport.scale*i+m,l=v.width/this.viewport.scale*i,f=v.height/this.viewport.scale*i;e.setAttribute("viewBox",`0 0 ${n} ${d}`),e.innerHTML=`
      ${a}
      <rect class="minimap-viewport" x="${k.toFixed(1)}" y="${h.toFixed(1)}" width="${Math.max(10,l).toFixed(1)}" height="${Math.max(8,f).toFixed(1)}" />
    `,e.onclick=p=>{let b=e.getBoundingClientRect(),I=p.clientX-b.left,w=p.clientY-b.top,T=(I-c)/i,x=(w-m)/i;this.viewport.x=v.width/2-T*this.viewport.scale,this.viewport.y=v.height/2-x*this.viewport.scale,this.applyViewportTransform()}}renderDrawer(){let e=this.root.querySelector("#inspector-drawer");if(!e||(e.classList.toggle("collapsed",!this.drawerOpen),!this.drawerOpen))return;let t=this.runStatus?.open_gates?.length??0;e.innerHTML=`
      <div class="drawer-tabs">
        <button class="drawer-tab ${this.drawerTab==="node"?"active":""}" data-drawer-tab="node">Inspector</button>
        <button class="drawer-tab ${this.drawerTab==="gate"?"active":""}" data-drawer-tab="gate">
          Gates ${t>0?`<span class="pill pill-amber">${t}</span>`:""}
        </button>
        <button class="drawer-tab ${this.drawerTab==="state"?"active":""}" data-drawer-tab="state">State &amp; Diff</button>
        <button class="drawer-tab ${this.drawerTab==="timeline"?"active":""}" data-drawer-tab="timeline">Events &amp; Chk</button>
        <button id="btn-close-drawer" class="drawer-close" title="Close drawer">\u2715</button>
      </div>
      <div id="drawer-body" class="drawer-body"></div>
    `,e.querySelectorAll("[data-drawer-tab]").forEach(n=>{n.addEventListener("click",()=>{this.drawerTab=n.dataset.drawerTab,this.renderHeader(),this.renderDrawer()})}),e.querySelector("#btn-close-drawer")?.addEventListener("click",()=>{this.drawerOpen=!1,this.renderHeader(),this.renderDrawer()});let s=e.querySelector("#drawer-body");switch(this.drawerTab){case"node":this.renderNodeInspector(s);break;case"gate":this.renderGateDrawer(s);break;case"state":this.renderStateDrawer(s);break;case"timeline":this.renderTimelineDrawer(s);break}}renderNodeInspector(e){let t=this.selectedNodeDetail?.node??(this.runStatus?.nodes??[]).find(p=>p.id===this.selectedNodeId);if(!t){e.innerHTML=`
        <div class="section-card">
          <h3 class="section-title">Node Inspector</h3>
          <p style="margin:0;color:var(--text-secondary);">
            Click any node on the canvas to inspect its status, live lease countdown, acceptance criteria, attempt history, artifacts, and operator override controls.
          </p>
        </div>
      `;return}let s=this.selectedNodeDetail,n=s?.attempts??[],d=s?.artifacts??[],i=s?.events??[],c=s?.failure_context??t.last_error,m=(this.runStatus?.edges??[]).filter(p=>p.is_back_edge&&(p.from===t.id||p.to===t.id)),a=n.find(p=>p.attempt===this.selectedAttempt)??n[n.length-1]??null,v=Xe(n),k=ze(n,c),h=Ue(t.acceptance_criteria??[],v,k),l=t.status==="failed"||t.status==="blocked",f=t.status==="in_progress";e.innerHTML=`
      <div class="section-card">
        <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
          <div>
            <div style="font-size:15px;font-weight:700;">${r(t.title)}</div>
            <div class="mono" style="font-size:11.5px;color:var(--text-muted);">${r(t.id)}</div>
          </div>
          <span class="pill ${Je(t.status)}"><span class="pill-dot"></span>${r(t.status)}</span>
        </div>
        ${t.description?`<p style="margin:2px 0 0;color:var(--text-secondary);">${r(t.description)}</p>`:""}
        <div class="kv-grid" style="margin-top:4px;">
          <span class="kv-label">Kind</span>
          <span class="kv-value mono">${r(t.kind)}</span>
          <span class="kv-label">Attempt</span>
          <span class="kv-value mono">Attempt ${t.attempt} / ${t.max_retries}</span>
          ${t.compartment?`<span class="kv-label">Compartment</span><span class="kv-value"><span class="pill pill-cyan mono">${r(t.compartment)}</span></span>`:""}
          <span class="kv-label">Assigned Agent</span>
          <span class="kv-value mono">${r(t.assigned_agent||"\u2014")}</span>
          <span class="kv-label">Lease TTL</span>
          <span class="kv-value mono">
            ${t.lease_expires_at?`<span data-lease-expires="${r(t.lease_expires_at)}">${r(we(t.lease_expires_at))}</span>`:"No active lease"}
          </span>
          <span class="kv-label">Progress</span>
          <span class="kv-value mono">${t.progress_percent}% ${t.progress_summary?`\u2014 ${r(t.progress_summary)}`:""}</span>
        </div>
      </div>

      <div class="section-card">
        <h3 class="section-title">Manual Operator Overrides</h3>
        <div class="override-bar">
          <button id="btn-override-retry" class="btn btn-sm btn-warn" ${l?"":"disabled"}>
            \u21BB Retry Node
          </button>
          <button id="btn-override-release" class="btn btn-sm btn-danger" ${f?"":"disabled"}>
            \u2298 Force-Release Lease
          </button>
        </div>
        <div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap;margin-top:4px;">
          ${m.length>0?`
            <select id="sel-bump-edge" class="select" style="flex:1;min-width:120px;">
              <option value="">All node back-edges</option>
              ${m.map(p=>`<option value="${r(p.id)}" ${this.budgetBumpEdgeId===p.id?"selected":""}>${r(p.id)} (${p.traversal_count}/${p.max_traversals})</option>`).join("")}
            </select>
          `:""}
          <input id="inp-bump-amount" class="input mono" type="number" min="1" max="50" value="${r(this.budgetBumpAmount)}" style="width:62px;" aria-label="Extra cycle budget" />
          <button id="btn-override-budget" class="btn btn-sm btn-primary">+ Increase Cycle Budget</button>
        </div>
      </div>

      ${c?`
        <div class="section-card" style="border-color:var(--crimson-stroke);">
          <h3 class="section-title" style="color:var(--crimson-text);">Failure Diagnostics / Back-Edge Context</h3>
          <pre class="code-block">${r(JSON.stringify(c,null,2))}</pre>
        </div>
      `:""}

      <div class="section-card">
        <h3 class="section-title">Acceptance Criteria (${h.length})</h3>
        ${h.length===0?'<div style="color:var(--text-muted);">No acceptance criteria declared on this node.</div>':`
          <ul class="criteria-list">
            ${h.map(p=>`
              <li class="criteria-item">
                <span class="pill ${p.state==="passed"?"pill-emerald":p.state==="failed"?"pill-crimson":"pill-slate"}">
                  ${p.state==="passed"?"\u2713 PASS":p.state==="failed"?"\u2715 FAIL":"\u25CB PENDING"}
                </span>
                <div style="min-width:0;flex:1;">
                  <div>${r(p.criterion)}</div>
                  ${p.evidence?`<div class="mono" style="font-size:11px;color:var(--text-secondary);margin-top:2px;">${r(p.evidence)}</div>`:""}
                </div>
              </li>
            `).join("")}
          </ul>
        `}
      </div>

      <div class="section-card">
        <h3 class="section-title">Attempt History (${n.length})</h3>
        ${n.length===0?'<div style="color:var(--text-muted);">No execution attempts recorded yet.</div>':`
          <div class="attempt-tabs">
            ${n.map(p=>`
              <button class="attempt-tab ${a?.attempt===p.attempt?"active":""}" data-attempt-num="${p.attempt}">
                Attempt ${p.attempt} [${r(p.status)}]
              </button>
            `).join("")}
          </div>
          ${a?je(a,i):""}
        `}
      </div>

      <div class="section-card">
        <h3 class="section-title">Artifacts (${d.length})</h3>
        ${d.length===0?'<div style="color:var(--text-muted);">No artifacts attached to this node yet.</div>':d.map(p=>Ye(p)).join("")}
      </div>
    `,e.querySelector("#btn-override-retry")?.addEventListener("click",()=>{this.handleNodeOverride(t.id,"retry")}),e.querySelector("#btn-override-release")?.addEventListener("click",()=>{this.handleNodeOverride(t.id,"release_lease")}),e.querySelector("#sel-bump-edge")?.addEventListener("change",p=>{this.budgetBumpEdgeId=p.target.value}),e.querySelector("#inp-bump-amount")?.addEventListener("input",p=>{this.budgetBumpAmount=p.target.value}),e.querySelector("#btn-override-budget")?.addEventListener("click",()=>{this.handleNodeOverride(t.id,"bump_budget")}),e.querySelectorAll("[data-attempt-num]").forEach(p=>{p.addEventListener("click",()=>{this.selectedAttempt=Number.parseInt(p.dataset.attemptNum??"1",10),this.renderDrawer()})}),this.bindCopyButtons(e)}renderGateDrawer(e){let t=this.runStatus?.open_gates??[];if(t.length===0){e.innerHTML=`
        <div class="section-card">
          <h3 class="section-title">Human-in-the-Loop Gates</h3>
          <p style="margin:0;color:var(--text-secondary);">No gates are currently open for this run.</p>
        </div>
      `;return}let s=t.find(i=>i.gate_id===this.selectedGateId)??t[0];this.selectedGateId=s.gate_id;let n=s.context??{},d=Array.isArray(n.artifact_ids)?n.artifact_ids:[];e.innerHTML=`
      ${t.length>1?`
        <div class="section-card">
          <h3 class="section-title">Open Gates (${t.length})</h3>
          <div class="attempt-tabs">
            ${t.map(i=>`
              <button class="attempt-tab ${i.gate_id===s.gate_id?"active":""}" data-select-gate="${r(i.gate_id)}">
                ${r(i.node_id)} (${r(i.gate_id.slice(0,10))})
              </button>
            `).join("")}
          </div>
        </div>
      `:""}

      <div class="section-card" style="border-color:var(--amber-stroke);">
        <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
          <strong class="mono">${r(s.node_id)}</strong>
          <span class="pill pill-amber">${r(s.status)}</span>
        </div>
        <div class="mono" style="font-size:11px;color:var(--text-muted);">
          Gate ID: ${r(s.gate_id)} \xB7 Opened ${r(J(s.created_at))}
        </div>
        <div style="padding:10px;border-radius:6px;background:rgba(15,23,42,0.85);border:1px solid var(--border-subtle);white-space:pre-wrap;">
          ${r(s.prompt)}
        </div>
        ${d.length>0?`
          <div>
            <div class="kv-label" style="margin-bottom:4px;">Referenced Artifacts</div>
            <div style="display:flex;flex-wrap:wrap;gap:4px;">
              ${d.map(i=>`<span class="pill pill-slate mono">${r(i)}</span>`).join("")}
            </div>
          </div>
        `:""}
        ${Object.keys(n).length>0?`
          <div>
            <div class="kv-label" style="margin-bottom:4px;">Gate Context</div>
            <pre class="code-block">${r(JSON.stringify(n,null,2))}</pre>
          </div>
        `:""}
      </div>

      <div class="section-card">
        <h3 class="section-title">Resolve Gate</h3>
        <div class="form-field">
          <label for="gate-operator">Resolved By</label>
          <input id="gate-operator" class="input" value="${r(this.gateOperatorName)}" placeholder="operator" />
        </div>
        <div class="form-field">
          <label for="gate-comment">Decision Comment / Revision Feedback</label>
          <textarea id="gate-comment" class="textarea" placeholder="Optional approval note or revision instructions\u2026">${r(this.gateComment)}</textarea>
        </div>
        <div class="form-field">
          <label for="gate-extra-budget">Extra Cycle Budget (optional, on revision)</label>
          <input id="gate-extra-budget" class="input mono" type="number" min="0" max="50" value="${r(this.gateExtraBudget)}" />
        </div>
        <div style="display:flex;flex-wrap:wrap;gap:8px;margin-top:4px;">
          <button id="btn-gate-approve" class="btn btn-success">\u2713 Approve</button>
          <button id="btn-gate-revision" class="btn btn-warn">\u21BB Request Revision</button>
          <button id="btn-gate-reject" class="btn btn-danger">\u2715 Reject</button>
        </div>
      </div>
    `,e.querySelectorAll("[data-select-gate]").forEach(i=>{i.addEventListener("click",()=>{this.selectedGateId=i.dataset.selectGate??null,this.renderDrawer()})}),e.querySelector("#gate-operator")?.addEventListener("input",i=>{this.gateOperatorName=i.target.value}),e.querySelector("#gate-comment")?.addEventListener("input",i=>{this.gateComment=i.target.value}),e.querySelector("#gate-extra-budget")?.addEventListener("input",i=>{this.gateExtraBudget=i.target.value}),e.querySelector("#btn-gate-approve")?.addEventListener("click",()=>{this.handleResolveGate(s.gate_id,"approved")}),e.querySelector("#btn-gate-revision")?.addEventListener("click",()=>{this.handleResolveGate(s.gate_id,"revision_requested")}),e.querySelector("#btn-gate-reject")?.addEventListener("click",()=>{this.handleResolveGate(s.gate_id,"rejected")})}renderStateDrawer(e){let t=this.runState?.state??this.runStatus?.state??{},s=this.runState?.state_schema??{},n=Array.from(new Set([...Object.keys(s),...Object.keys(t)])).sort(),d=[...this.events].filter(i=>i.state_delta&&Object.keys(i.state_delta).length>0).reverse();e.innerHTML=`
      <div class="section-card">
        <h3 class="section-title">
          <span>Shared Run State (${n.length} key${n.length===1?"":"s"})</span>
          <span class="pill pill-slate mono">${this.runState?.strict_state?"strict_state":"open_state"}</span>
        </h3>
        ${n.length===0?'<div style="color:var(--text-muted);">No shared state keys recorded for this run.</div>':n.map(i=>{let c=s[i],m=c?c.conflict?`${c.reducer} (${c.conflict})`:c.reducer:"untyped",a=t[i];return`
                    <div class="state-entry">
                      <div class="state-entry-header">
                        <span class="state-key">${r(i)}</span>
                        <span class="reducer-badge">${r(m)}</span>
                      </div>
                      ${ue(a)}
                    </div>
                  `}).join("")}
      </div>

      <div class="section-card">
        <h3 class="section-title">Event-by-Event State Delta Diffs (${d.length})</h3>
        ${d.length===0?'<div style="color:var(--text-muted);">No state delta events emitted yet.</div>':d.map(i=>`
              <div class="event-item">
                <div class="event-header">
                  <span>
                    <span class="event-seq">#${i.seq}</span>
                    <span class="event-type">${r(i.event_type)}</span>
                    ${i.node_id?`<span class="mono" style="color:var(--text-secondary);">(${r(i.node_id)})</span>`:""}
                  </span>
                  <span class="mono" style="color:var(--text-muted);font-size:11px;">${r(J(i.ts))}</span>
                </div>
                <pre class="code-block">${r(JSON.stringify(i.state_delta,null,2))}</pre>
              </div>
            `).join("")}
      </div>
    `}renderTimelineDrawer(e){let t=Array.from(new Set(this.events.map(a=>a.event_type))).sort(),s=Array.from(new Set(this.events.map(a=>a.node_id).filter(a=>!!a))).sort(),n=[...this.events].reverse().filter(a=>{if(this.eventTypeFilter&&a.event_type!==this.eventTypeFilter||this.eventNodeFilter&&a.node_id!==this.eventNodeFilter)return!1;let v=this.eventSearchQuery.trim().toLowerCase();return!(v&&!`${a.seq} ${a.event_type} ${a.actor_id} ${a.node_id??""} ${JSON.stringify(a.payload)}`.toLowerCase().includes(v))}),d=this.checkpoints.map(a=>`<option value="${r(a.checkpoint_id)}">#${a.event_seq} \u2014 ${r(a.label)} (${r(a.reason)})</option>`).join("");e.innerHTML=`
      <div class="section-card">
        <h3 class="section-title">Checkpoints (${this.checkpoints.length})</h3>
        <div style="display:flex;gap:6px;">
          <input id="inp-chk-label" class="input" style="flex:1;" placeholder="Checkpoint label (e.g. pre-refactor)" value="${r(this.checkpointLabelDraft)}" />
          <button id="btn-create-chk" class="btn btn-sm btn-primary">Create Checkpoint</button>
        </div>
        ${this.checkpoints.length===0?'<div style="color:var(--text-muted);">No checkpoints saved yet.</div>':[...this.checkpoints].reverse().map(a=>`
              <div class="checkpoint-item">
                <div class="event-header">
                  <strong>${r(a.label)}</strong>
                  <span class="pill pill-slate mono">seq #${a.event_seq} \xB7 ${r(a.reason)}</span>
                </div>
                <div class="mono" style="font-size:11px;color:var(--text-muted);">
                  ${r(a.checkpoint_id)} \xB7 ${r(J(a.created_at))}
                </div>
                <div class="checkpoint-actions">
                  <button class="btn btn-sm" data-inspect-chk="${r(a.checkpoint_id)}">Inspect Snapshot</button>
                  <button class="btn btn-sm btn-warn" data-rollback-chk="${r(a.checkpoint_id)}">Rollback / Fork\u2026</button>
                </div>
              </div>
            `).join("")}
        ${this.inspectedCheckpoint?`
          <div style="border-top:1px solid var(--border-subtle);padding-top:8px;">
            <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px;">
              <strong>Snapshot: ${r(this.inspectedCheckpoint.checkpoint.label)} (seq #${this.inspectedCheckpoint.snapshot.event_seq})</strong>
              <button id="btn-close-snapshot" class="btn btn-sm">\u2715</button>
            </div>
            <div class="kv-grid" style="margin-bottom:6px;">
              <span class="kv-label">Run Status</span>
              <span class="kv-value mono">${r(this.inspectedCheckpoint.snapshot.status)} (rev ${this.inspectedCheckpoint.snapshot.revision})</span>
              <span class="kv-label">Node Counts</span>
              <span class="kv-value mono">${r(Ke(this.inspectedCheckpoint.snapshot.counts))}</span>
            </div>
            <pre class="code-block">${r(JSON.stringify(this.inspectedCheckpoint.snapshot.state,null,2))}</pre>
          </div>
        `:""}
      </div>

      ${this.checkpoints.length>0?`
        <div class="section-card">
          <h3 class="section-title">Diff Checkpoints</h3>
          <div style="display:flex;gap:6px;flex-wrap:wrap;">
            <select id="sel-diff-a" class="select" style="flex:1;min-width:140px;">
              <option value="">Base checkpoint\u2026</option>
              ${d}
            </select>
            <select id="sel-diff-b" class="select" style="flex:1;min-width:140px;">
              <option value="__live__">Compare vs Live Run</option>
              ${d}
            </select>
          </div>
          ${this.renderCheckpointDiffView()}
        </div>
      `:""}

      <div class="section-card">
        <h3 class="section-title">Audit Event Stream (${n.length}/${this.events.length})</h3>
        <div style="display:flex;gap:6px;flex-wrap:wrap;">
          <input id="ev-search" class="input" style="flex:1;min-width:120px;" placeholder="Filter payload/actor\u2026" value="${r(this.eventSearchQuery)}" />
          <select id="ev-type-filter" class="select">
            <option value="">All types</option>
            ${t.map(a=>`<option value="${r(a)}" ${this.eventTypeFilter===a?"selected":""}>${r(a)}</option>`).join("")}
          </select>
          <select id="ev-node-filter" class="select">
            <option value="">All nodes</option>
            ${s.map(a=>`<option value="${r(a)}" ${this.eventNodeFilter===a?"selected":""}>${r(a)}</option>`).join("")}
          </select>
        </div>
        ${n.length===0?'<div style="color:var(--text-muted);">No matching events.</div>':n.slice(0,120).map(a=>`
              <div class="event-item">
                <div class="event-header">
                  <span>
                    <span class="event-seq">#${a.seq}</span>
                    <span class="event-type">${r(a.event_type)}</span>
                  </span>
                  <span class="mono" style="font-size:10.5px;color:var(--text-muted);">${r(J(a.ts))}</span>
                </div>
                <div class="mono" style="font-size:11px;color:var(--text-secondary);">
                  ${r(a.actor_type)}:${r(a.actor_id)}
                  ${a.node_id?` \xB7 node=${r(a.node_id)}`:""}
                  ${a.edge_id?` \xB7 edge=${r(a.edge_id)}`:""}
                </div>
                ${a.payload&&Object.keys(a.payload).length>0?`<details class="json-details"><summary>payload</summary><pre class="code-block">${r(JSON.stringify(a.payload,null,2))}</pre></details>`:""}
              </div>
            `).join("")}
      </div>
    `;let i=e.querySelector("#inp-chk-label");i?.addEventListener("input",()=>{this.checkpointLabelDraft=i.value}),e.querySelector("#btn-create-chk")?.addEventListener("click",()=>{this.handleCreateCheckpoint()}),e.querySelectorAll("[data-inspect-chk]").forEach(a=>{a.addEventListener("click",()=>{let v=a.dataset.inspectChk;v&&this.inspectCheckpoint(v)})}),e.querySelector("#btn-close-snapshot")?.addEventListener("click",()=>{this.inspectedCheckpoint=null,this.renderDrawer()}),e.querySelectorAll("[data-rollback-chk]").forEach(a=>{a.addEventListener("click",()=>{let v=a.dataset.rollbackChk,k=this.checkpoints.find(h=>h.checkpoint_id===v);k&&(this.rollbackModal={checkpoint:k,mode:"in_place",reason:"",submitting:!1},this.renderModal())})});let c=e.querySelector("#sel-diff-a"),m=e.querySelector("#sel-diff-b");c&&(c.value=this.diffCheckpointA,c.addEventListener("change",()=>{this.diffCheckpointA=c.value,this.loadCheckpointDiff()})),m&&(m.value=this.diffCheckpointB||"__live__",m.addEventListener("change",()=>{this.diffCheckpointB=m.value,this.loadCheckpointDiff()})),e.querySelector("#ev-search")?.addEventListener("input",a=>{this.eventSearchQuery=a.target.value,this.renderDrawer()}),e.querySelector("#ev-type-filter")?.addEventListener("change",a=>{this.eventTypeFilter=a.target.value,this.renderDrawer()}),e.querySelector("#ev-node-filter")?.addEventListener("change",a=>{this.eventNodeFilter=a.target.value,this.renderDrawer()})}renderCheckpointDiffView(){if(!this.diffDetailA)return'<div style="color:var(--text-muted);font-size:11.5px;">Select a base checkpoint to compare node statuses and shared state.</div>';let e=this.diffDetailA.snapshot,t=this.diffDetailB?this.diffDetailB.snapshot.nodes:this.runStatus?.nodes??[],s=this.diffDetailB?this.diffDetailB.snapshot.state:this.runState?.state??this.runStatus?.state??{},n=new Map(e.nodes.map(v=>[v.id,v])),d=new Map(t.map(v=>[v.id,v])),i=Array.from(new Set([...n.keys(),...d.keys()])).sort(),c=[];for(let v of i){let k=n.get(v),h=d.get(v);!k&&h?c.push(`<div class="diff-added mono">+ ${r(v)}: ${r(h.status)}</div>`):k&&!h?c.push(`<div class="diff-removed mono">- ${r(v)}: ${r(k.status)}</div>`):k&&h&&(k.status!==h.status||k.attempt!==h.attempt)&&c.push(`<div class="diff-changed mono">~ ${r(v)}: ${r(k.status)} (att ${k.attempt}) \u2192 ${r(h.status)} (att ${h.attempt})</div>`)}let m=Array.from(new Set([...Object.keys(e.state??{}),...Object.keys(s??{})])).sort(),a=[];for(let v of m){let k=JSON.stringify(e.state?.[v]),h=JSON.stringify(s?.[v]);k!==h&&a.push(`<div class="diff-changed mono">~ state.${r(v)}: ${r(k??"undefined")} \u2192 ${r(h??"undefined")}</div>`)}return c.length===0&&a.length===0?'<div style="color:var(--emerald-text);font-size:12px;">Snapshots are identical.</div>':`
      <div class="code-block" style="display:flex;flex-direction:column;gap:3px;">
        ${c.join("")}
        ${a.join("")}
      </div>
    `}renderModal(){let e=this.root.querySelector("#modal-slot");if(e){if(this.rollbackModal){let t=this.rollbackModal;e.innerHTML=`
        <div class="modal-backdrop" role="dialog" aria-modal="true">
          <div class="modal-card">
            <div class="modal-header">
              <span>Rollback / Fork from Checkpoint</span>
              <button id="btn-modal-cancel" class="btn btn-sm">\u2715</button>
            </div>
            <div style="color:var(--text-secondary);">
              Target checkpoint: <strong class="mono">${r(t.checkpoint.label)}</strong> (seq #${t.checkpoint.event_seq}).
              Event history is preserved in both modes.
            </div>
            <div class="form-field">
              <label for="rb-mode">Mode</label>
              <select id="rb-mode" class="select">
                <option value="in_place" ${t.mode==="in_place"?"selected":""}>in_place \u2014 Rewind active run &amp; revoke active leases</option>
                <option value="fork" ${t.mode==="fork"?"selected":""}>fork \u2014 Create new branched run without modifying original</option>
              </select>
            </div>
            <div class="form-field">
              <label for="rb-reason">Reason</label>
              <input id="rb-reason" class="input" value="${r(t.reason)}" placeholder="Optional audit reason\u2026" />
            </div>
            <div class="modal-footer">
              <button id="btn-rb-cancel" class="btn">Cancel</button>
              <button id="btn-rb-confirm" class="btn ${t.mode==="fork"?"btn-primary":"btn-danger"}" ${t.submitting?"disabled":""}>
                ${t.submitting?"Applying\u2026":t.mode==="fork"?"Confirm Fork":"Confirm Rollback"}
              </button>
            </div>
          </div>
        </div>
      `;let s=()=>{this.rollbackModal=null,this.renderModal()};e.querySelector("#btn-modal-cancel")?.addEventListener("click",s),e.querySelector("#btn-rb-cancel")?.addEventListener("click",s),e.querySelector("#rb-mode")?.addEventListener("change",n=>{this.rollbackModal&&(this.rollbackModal.mode=n.target.value,this.renderModal())}),e.querySelector("#rb-reason")?.addEventListener("input",n=>{this.rollbackModal&&(this.rollbackModal.reason=n.target.value)}),e.querySelector("#btn-rb-confirm")?.addEventListener("click",()=>{this.handleConfirmRollback()});return}if(this.tokenModalOpen){e.innerHTML=`
        <div class="modal-backdrop" role="dialog" aria-modal="true">
          <div class="modal-card">
            <div class="modal-header">
              <span>Hub Operator Token (X-Organon-Token)</span>
              <button id="btn-tok-close" class="btn btn-sm">\u2715</button>
            </div>
            <div style="color:var(--text-secondary);">
              Mutating operator controls (gate resolution, pause/resume, node overrides, checkpoints, rollback) require the per-hub 256-bit CSRF token stored in <code>sessionStorage</code>.
            </div>
            <div class="form-field">
              <label for="inp-hub-token">Token</label>
              <input id="inp-hub-token" class="input mono" type="password" value="${r(this.api.getToken()??"")}" placeholder="Paste 64-char hex token from visualizer_url" />
            </div>
            <div class="modal-footer">
              <button id="btn-tok-cancel" class="btn">Cancel</button>
              <button id="btn-tok-save" class="btn btn-primary">Save to Session</button>
            </div>
          </div>
        </div>
      `;let t=()=>{this.tokenModalOpen=!1,this.renderModal()};e.querySelector("#btn-tok-close")?.addEventListener("click",t),e.querySelector("#btn-tok-cancel")?.addEventListener("click",t),e.querySelector("#btn-tok-save")?.addEventListener("click",()=>{let s=e.querySelector("#inp-hub-token")?.value.trim()??"";this.api.setToken(s||null);try{s?window.sessionStorage.setItem(te,s):window.sessionStorage.removeItem(te)}catch{}this.tokenModalOpen=!1,this.renderHeader(),this.renderModal(),this.toast("success",s?"Operator token saved in sessionStorage.":"Operator token cleared.")});return}e.innerHTML=""}}bindCopyButtons(e){e.querySelectorAll("[data-copy-text]").forEach(t=>{t.addEventListener("click",()=>{let s=t.dataset.copyText??"";s&&navigator.clipboard?.writeText&&navigator.clipboard.writeText(s).then(()=>this.toast("info","Copied to clipboard."),()=>this.toast("error","Clipboard write denied."))})})}toast(e,t){let s=this.nextToastId++;this.toasts.push({id:s,kind:e,message:t}),this.renderToasts(),window.setTimeout(()=>{this.toasts=this.toasts.filter(n=>n.id!==s),this.renderToasts()},4200)}showError(e,t){e instanceof se?this.toast("error",`${e.code}: ${e.message}`):e instanceof Error?this.toast("error",`${t}: ${e.message}`):this.toast("error",t)}renderToasts(){let e=this.root.querySelector("#toast-stack");e&&(e.innerHTML=this.toasts.map(t=>`<div class="toast toast-${t.kind}">${r(t.message)}</div>`).join(""))}};function Ve(o,e,t,s,n){switch(o){case"rounded-rect":return`<rect class="node-shape" x="${e}" y="${t}" width="${s}" height="${n}" rx="10" ry="10" />`;case"compound-card":return`<rect class="node-shape" x="${e}" y="${t}" width="${s}" height="${n}" rx="10" ry="10" stroke-dasharray="6 4" />`;case"hexagon":return`<polygon class="node-shape" points="${[`${e+16},${t}`,`${e+s-16},${t}`,`${e+s},${t+n/2}`,`${e+s-16},${t+n}`,`${e+16},${t+n}`,`${e},${t+n/2}`].join(" ")}" />`;case"octagon":return`<polygon class="node-shape" points="${[`${e+15},${t}`,`${e+s-15},${t}`,`${e+s},${t+15}`,`${e+s},${t+n-15}`,`${e+s-15},${t+n}`,`${e+15},${t+n}`,`${e},${t+n-15}`,`${e},${t+15}`].join(" ")}" />`;case"bar":return`
        <rect class="node-shape" x="${e}" y="${t}" width="${s}" height="${n}" rx="6" ry="6" />
        <line x1="${e+8}" y1="${t+8}" x2="${e+8}" y2="${t+n-8}" stroke="currentColor" stroke-opacity="0.25" stroke-width="2" />
        <line x1="${e+s-8}" y1="${t+8}" x2="${e+s-8}" y2="${t+n-8}" stroke="currentColor" stroke-opacity="0.25" stroke-width="2" />
      `}}function je(o,e){let t=e.filter(s=>{let n=s.payload?.attempt;return n===o.attempt||!n&&s.ts>=o.started_at&&(!o.finished_at||s.ts<=o.finished_at)});return`
    <div style="display:flex;flex-direction:column;gap:8px;margin-top:4px;">
      <div class="kv-grid">
        <span class="kv-label">Status</span>
        <span class="kv-value mono">${r(o.status)}</span>
        <span class="kv-label">Agent</span>
        <span class="kv-value mono">${r(o.agent_id||"\u2014")}</span>
        <span class="kv-label">Started</span>
        <span class="kv-value mono">${r(J(o.started_at))}</span>
        ${o.finished_at?`<span class="kv-label">Finished</span><span class="kv-value mono">${r(J(o.finished_at))}</span>`:""}
        ${o.summary?`<span class="kv-label">Summary</span><span class="kv-value">${r(o.summary)}</span>`:""}
      </div>
      ${o.diagnostics&&Object.keys(o.diagnostics).length>0?`
        <div>
          <div class="kv-label" style="margin-bottom:3px;">Diagnostics</div>
          <pre class="code-block">${r(JSON.stringify(o.diagnostics,null,2))}</pre>
        </div>
      `:""}
      ${o.state_delta&&Object.keys(o.state_delta).length>0?`
        <div>
          <div class="kv-label" style="margin-bottom:3px;">State Delta</div>
          <pre class="code-block">${r(JSON.stringify(o.state_delta,null,2))}</pre>
        </div>
      `:""}
      ${t.length>0?`
        <div>
          <div class="kv-label" style="margin-bottom:4px;">Progress &amp; Logs (${t.length})</div>
          <div style="display:flex;flex-direction:column;gap:4px;">
            ${t.map(s=>`
              <div class="event-item">
                <div class="event-header">
                  <span><span class="event-seq">#${s.seq}</span> <span class="event-type">${r(s.event_type)}</span></span>
                  <span class="mono" style="font-size:10.5px;color:var(--text-muted);">${r(J(s.ts))}</span>
                </div>
                ${s.payload?.summary?`<div>${r(String(s.payload.summary))}</div>`:s.payload?.log_entry?`<div class="mono" style="font-size:11px;">${r(JSON.stringify(s.payload.log_entry))}</div>`:""}
              </div>
            `).join("")}
          </div>
        </div>
      `:""}
    </div>
  `}function Ye(o){let e=/^https?:\/\//i.test(o.uri_or_path);return`
    <div class="artifact-item">
      <div class="artifact-row">
        <span class="pill pill-cyan mono">${r(o.kind)}</span>
        <span class="mono" style="font-size:10.5px;color:var(--text-muted);">att #${o.attempt} \xB7 ${r(J(o.created_at))}</span>
      </div>
      <div class="artifact-row">
        ${e?`<a class="artifact-link mono" href="${r(o.uri_or_path)}" target="_blank" rel="noopener noreferrer">${r(o.uri_or_path)}</a>`:`<code style="word-break:break-all;">${r(o.uri_or_path)}</code>`}
        <button class="btn btn-sm" data-copy-text="${r(o.uri_or_path)}" title="Copy URI/path">Copy</button>
      </div>
      ${o.sha256?`
        <div class="artifact-row" style="font-size:11px;color:var(--text-secondary);">
          <span class="mono">sha256: ${r(o.sha256.slice(0,16))}\u2026</span>
          <button class="btn btn-sm" data-copy-text="${r(o.sha256)}" title="Copy full SHA-256">Copy SHA</button>
        </div>
      `:""}
    </div>
  `}function ue(o,e=0){if(o==null)return'<span class="json-leaf-null mono">null</span>';if(typeof o=="string")return`<span class="json-leaf-string mono">"${r(o)}"</span>`;if(typeof o=="number")return`<span class="json-leaf-number mono">${o}</span>`;if(typeof o=="boolean")return`<span class="json-leaf-bool mono">${String(o)}</span>`;if(Array.isArray(o))return o.length===0?'<span class="mono" style="color:var(--text-muted);">[]</span>':`
      <details class="json-details" ${e<1?"open":""}>
        <summary>Array(${o.length})</summary>
        <div style="padding-left:12px;border-left:1px solid var(--border-subtle);margin-top:3px;display:flex;flex-direction:column;gap:2px;">
          ${o.map((t,s)=>`<div><span style="color:var(--text-muted);">${s}:</span> ${ue(t,e+1)}</div>`).join("")}
        </div>
      </details>
    `;if(typeof o=="object"){let t=Object.entries(o);return t.length===0?'<span class="mono" style="color:var(--text-muted);">{}</span>':`
      <details class="json-details" ${e<1?"open":""}>
        <summary>Object(${t.length} keys)</summary>
        <div style="padding-left:12px;border-left:1px solid var(--border-subtle);margin-top:3px;display:flex;flex-direction:column;gap:2px;">
          ${t.map(([s,n])=>`<div><span style="color:#93c5fd;">${r(s)}:</span> ${ue(n,e+1)}</div>`).join("")}
        </div>
      </details>
    `}return`<span class="mono">${r(String(o))}</span>`}function Xe(o){for(let e=o.length-1;e>=0;e--){let s=o[e].diagnostics?.criteria_results;if(Array.isArray(s))return s}return[]}function ze(o,e){let t=new Set,s=n=>{let d=n?.failing_criteria;if(Array.isArray(d))for(let i of d)typeof i=="string"&&t.add(i)};return s(e),o.length>0&&s(o[o.length-1].diagnostics),t}function Ue(o,e,t){let s=new Map;for(let i of e)s.set(i.criterion,i);let n=new Set,d=[];for(let i of o){n.add(i);let c=s.get(i);c?d.push({criterion:i,state:c.passed?"passed":"failed",evidence:c.evidence}):t.has(i)?d.push({criterion:i,state:"failed"}):d.push({criterion:i,state:"pending"})}for(let i of e)n.has(i.criterion)||d.push({criterion:i.criterion,state:i.passed?"passed":"failed",evidence:i.evidence});return d}function we(o){let e=Date.parse(o)-Date.now();if(!Number.isFinite(e))return o;if(e<=0)return"Expired";let t=Math.ceil(e/1e3),s=Math.floor(t/60),n=t%60;return s>0?`${s}m ${String(n).padStart(2,"0")}s remaining`:`${n}s remaining`}function J(o){let e=new Date(o);return Number.isNaN(e.getTime())?o:e.toISOString().replace("T"," ").slice(0,19)+"Z"}function Ke(o){return Object.entries(o).filter(([,e])=>e>0).map(([e,t])=>`${e}:${t}`).join(" \xB7 ")}function Se(o){switch(o){case"connected":return{cls:"pill-emerald",label:"SSE Live"};case"connecting":return{cls:"pill-cyan",label:"SSE Connecting"};case"reconnecting":return{cls:"pill-amber",label:"SSE Reconnecting"};default:return{cls:"pill-slate",label:"SSE Idle"}}}function Je(o){switch(o){case"pending":return"pill-slate";case"ready":return"pill-cyan";case"in_progress":return"pill-blue";case"blocked":return"pill-amber";case"passed":return"pill-emerald";case"failed":return"pill-crimson";case"skipped":return"pill-dimmed"}}function xe(o){switch(o){case"running":return"pill-blue";case"waiting_gate":case"paused":return"pill-amber";case"completed":return"pill-emerald";case"failed":case"aborted":return"pill-crimson";default:return"pill-slate"}}function Qe(o){switch(o){case"ready":return"#22d3ee";case"in_progress":return"#3b82f6";case"blocked":return"#f59e0b";case"passed":return"#10b981";case"failed":return"#ef4444";case"skipped":return"#334155";default:return"#64748b"}}function ee(o,e){return o.length<=e?o:`${o.slice(0,Math.max(1,e-1))}\u2026`}function pe(o,e,t){return Math.max(e,Math.min(t,o))}function r(o){return o.replace(/&/g,"&amp;").replace(/</g,"&lt;").replace(/>/g,"&gt;").replace(/"/g,"&quot;").replace(/'/g,"&#39;")}var Ee=document.getElementById("app");Ee&&new he(Ee);
