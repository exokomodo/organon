// Organon Live Web Visualizer — Copyright 2026 ExoKomodo (MIT-0).
var te="organon.hub.token",Ce="X-Organon-Token";function ge(a,e,t){let s=new URLSearchParams(a.search),n=s.get("token")?.trim()||null,d=s.get("gate")?.trim()||null,i=n,c=!1;if(n){if(e)try{e.setItem(te,n)}catch{}s.delete("token"),c=!0}else if(e)try{i=e.getItem(te)?.trim()||null}catch{i=null}let g=s.toString(),r=a.pathname+(g?`?${g}`:"")+(a.hash||"");if(c&&t)try{t.replaceState(null,"",r)}catch{}let f=_e(a.pathname);return{token:i,tokenScrubbed:c,initialRunId:f,initialGateId:d,scrubbedUrl:r}}function _e(a){let e=/^\/runs\/([^/?#]+)\/?$/.exec(a);if(!e)return null;try{return decodeURIComponent(e[1])}catch{return e[1]}}var se=class extends Error{status;code;details;constructor(e,t,s,n){super(s),this.name="ApiError",this.status=e,this.code=t,this.details=n}},ie=class{token;baseUrl;fetchImpl;constructor(e){this.token=e?.token??null,this.baseUrl=(e?.baseUrl??"").replace(/\/+$/,""),this.fetchImpl=e?.fetchImpl??((...t)=>fetch(...t))}setToken(e){this.token=e?.trim()||null}getToken(){return this.token}hasToken(){return!!(this.token&&this.token.length>0)}async request(e,t,s){let n={Accept:"application/json"};e==="POST"&&(n["Content-Type"]="application/json",this.token&&(n[Ce]=this.token));let d=await this.fetchImpl(`${this.baseUrl}${t}`,{method:e,headers:n,body:e==="POST"?JSON.stringify(s??{}):void 0,credentials:"same-origin"}),i=await d.text(),c=null;if(i.trim().length>0)try{c=JSON.parse(i)}catch{c=null}if(!d.ok){let g=c,r=g?.error?.code??`HTTP_${d.status}`,f=g?.error?.message??(i.trim()||`Request failed with HTTP ${d.status}`);throw new se(d.status,r,f,g?.error?.details)}return c}getHealth(){return this.request("GET","/healthz")}listRuns(){return this.request("GET","/api/runs")}getRun(e){return this.request("GET",`/api/runs/${encodeURIComponent(e)}`)}getRunState(e){return this.request("GET",`/api/runs/${encodeURIComponent(e)}/state`)}getNodeDetail(e,t){return this.request("GET",`/api/runs/${encodeURIComponent(e)}/nodes/${encodeURIComponent(t)}`)}getEvents(e,t){let s=new URLSearchParams;t?.afterSeq!==void 0&&t.afterSeq>0&&s.set("after_seq",String(t.afterSeq)),t?.limit!==void 0&&t.limit>0&&s.set("limit",String(t.limit)),t?.nodeId&&s.set("node_id",t.nodeId),t?.eventTypes&&t.eventTypes.length>0&&s.set("event_types",t.eventTypes.join(","));let n=s.toString();return this.request("GET",`/api/runs/${encodeURIComponent(e)}/events${n?`?${n}`:""}`)}listCheckpoints(e){return this.request("GET",`/api/runs/${encodeURIComponent(e)}/checkpoints`)}getCheckpointDetail(e,t){return this.request("GET",`/api/runs/${encodeURIComponent(e)}/checkpoints/${encodeURIComponent(t)}`)}createCheckpoint(e,t){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/checkpoints`,{label:t})}resolveGate(e,t,s){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/gates/${encodeURIComponent(t)}/resolve`,s)}overrideNode(e,t,s){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/nodes/${encodeURIComponent(t)}/override`,s)}pauseRun(e,t="operator",s){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/pause`,{actor:t,reason:s})}resumeRun(e,t="operator",s){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/resume`,{actor:t,reason:s})}rollbackRun(e,t){return this.request("POST",`/api/runs/${encodeURIComponent(e)}/rollback`,t)}};var me={task:{width:212,height:78,shape:"rounded-rect"},verification:{width:222,height:82,shape:"hexagon"},gate:{width:204,height:82,shape:"octagon"},fanout:{width:112,height:92,shape:"bar"},join:{width:112,height:92,shape:"bar"},subgraph:{width:226,height:86,shape:"compound-card"}},Te=76,Me=34,Ie=68,Ne=40,Ae=28,qe=24,le=44,Oe=46,Pe=38,ae=48,re=44;function ce(a,e){let t=me[a]??me.task,s="slate";switch(e){case"pending":s="slate";break;case"ready":s="cyan";break;case"in_progress":s="blue";break;case"blocked":s="amber";break;case"passed":s="emerald";break;case"failed":s="crimson";break;case"skipped":s="dimmed";break}return{kind:a,status:e,shape:t.shape,width:t.width,height:t.height,palette:s,pulse:e==="in_progress",strikethrough:e==="skipped",showProgress:e==="in_progress"}}function He(a,e){let t=Math.max(1,e),s=Math.max(0,a);return s===0?"muted":s>=t?"exhausted":s===t-1||s/t>=.66?"warn":"active"}function ye(a,e){let t=new Set(a.map(p=>p.id)),s=[...e].filter(p=>t.has(p.from)&&t.has(p.to)).sort((p,l)=>p.id.localeCompare(l.id)),n=[],d=[];for(let p of s)p.is_back_edge||p.from===p.to?d.push(p):n.push(p);let i=new Map;for(let p of a)i.set(p.id,[]);for(let p of n)i.get(p.from)?.push(p);let c=new Map,g=[...t].sort((p,l)=>p.localeCompare(l)),r=new Set,f=p=>{c.set(p,1);let l=i.get(p)??[];for(let m of l){let $=c.get(m.to)??0;$===1?r.add(m.id):$===0&&f(m.to)}c.set(p,2)};for(let p of g)(c.get(p)??0)===0&&f(p);let w=[];for(let p of n)r.has(p.id)?d.push({...p,is_back_edge:!0}):w.push(p);return d.sort((p,l)=>p.id.localeCompare(l.id)),{forwardEdges:w,backEdges:d}}function De(a,e){let t={total:0,passed:0,failed:0,inProgress:0,blocked:0,ready:0,pending:0,skipped:0},s=n=>{let d=e.get(n)??[];for(let i of d){if((e.get(i.id)??[]).length>0){s(i.id);continue}switch(t.total+=1,i.status){case"passed":t.passed+=1;break;case"failed":t.failed+=1;break;case"in_progress":t.inProgress+=1;break;case"blocked":t.blocked+=1;break;case"ready":t.ready+=1;break;case"pending":t.pending+=1;break;case"skipped":t.skipped+=1;break}}};return s(a),t}function Ge(a,e,t,s){let n=new Map;if(a.length===0)return{width:0,height:0,placements:n};let d=new Set(a),i=[...a].sort((h,k)=>h.localeCompare(k)),c=new Map,g=new Map;for(let h of i)c.set(h,[]),g.set(h,[]);let r=new Set;for(let h of t){if(h.from===h.to||!d.has(h.from)||!d.has(h.to))continue;let k=`${h.from}\0${h.to}`;r.has(k)||(r.add(k),c.get(h.from).push(h.to),g.get(h.to).push(h.from))}let f=new Map,w=new Map;for(let h of i)f.set(h,[]),w.set(h,[]);let p=new Map,l=new Set,m=h=>{p.set(h,1);for(let k of(c.get(h)??[]).sort((R,M)=>R.localeCompare(M))){let R=p.get(k)??0;R===1?l.add(`${h}\0${k}`):R===0&&m(k)}p.set(h,2)};for(let h of i)(p.get(h)??0)===0&&m(h);for(let h of i)for(let k of c.get(h)??[])l.has(`${h}\0${k}`)||(f.get(h).push(k),w.get(k).push(h));let $=new Map,b=new Map,v=[];for(let h of i){let k=w.get(h).length;$.set(h,k),b.set(h,0),k===0&&v.push(h)}let S=0;for(;S<v.length;){let h=v[S++],k=b.get(h)??0;for(let R of f.get(h)??[]){let M=k+1;M>(b.get(R)??0)&&b.set(R,M);let L=($.get(R)??1)-1;$.set(R,L),L===0&&v.push(R)}}let T=0;for(let h of b.values())h>T&&(T=h);let E=Array.from({length:T+1},()=>[]);for(let h of i)E[b.get(h)??0].push(h);let N=new Map;(()=>{for(let h of E)h.forEach((k,R)=>N.set(k,R))})();let Y=(h,k)=>{let R=E[h],M=new Map;for(let L of R){let I=k.get(L)??[];if(I.length===0)M.set(L,N.get(L)??0);else{let q=0;for(let j of I)q+=N.get(j)??0;M.set(L,q/I.length)}}R.sort((L,I)=>{let q=(M.get(L)??0)-(M.get(I)??0);return Math.abs(q)>1e-6?q:L.localeCompare(I)}),R.forEach((L,I)=>N.set(L,I))};for(let h=0;h<4;h++){for(let k=1;k<E.length;k++)Y(k,w);for(let k=E.length-2;k>=0;k--)Y(k,f)}let _=s==="LR"?Te:Ie,D=s==="LR"?Me:Ne,G=[],F=[];for(let h of E){let k=0,R=0;for(let M=0;M<h.length;M++){let L=e.get(h[M])??{width:200,height:76},I=s==="LR"?L.width:L.height,q=s==="LR"?L.height:L.width;I>k&&(k=I),R+=q,M>0&&(R+=D)}G.push(k),F.push(R)}let V=Math.max(0,...F),P=0;for(let h=0;h<E.length;h++){let k=E[h],R=G[h],M=F[h],L=(V-M)/2;for(let I=0;I<k.length;I++){let q=k[I],j=e.get(q)??{width:200,height:76};if(s==="LR"){let Z=P+(R-j.width)/2,u=L;n.set(q,{id:q,x:Z,y:u,width:j.width,height:j.height,rank:h,order:I}),L+=j.height+D}else{let Z=L,u=P+(R-j.height)/2;n.set(q,{id:q,x:Z,y:u,width:j.width,height:j.height,rank:h,order:I}),L+=j.width+D}}P+=R,h<E.length-1&&(P+=_)}return{width:s==="LR"?P:V,height:s==="LR"?V:P,placements:n}}function $e(a,e,t){let s=t?.orientation??"LR",n=t?.collapsedSubgraphs??new Set,d=new Map;for(let u of a)d.set(u.id,u);let i=ye(a,e);if(a.length===0)return{orientation:s,width:640,height:360,bounds:{minX:0,minY:0,maxX:640,maxY:360},nodes:[],containers:[],forwardEdges:[],backEdges:[],fas:i};let c=new Map,g=[];for(let u of a){let x=u.parent_node_id&&d.has(u.parent_node_id)&&u.parent_node_id!==u.id?u.parent_node_id:null;if(x){let C=c.get(x)??[];C.push(u),c.set(x,C)}else g.push(u)}let r=new Set,f=new Map;for(let u of a)(u.kind==="subgraph"||(c.get(u.id)?.length??0)>0)&&(r.add(u.id),f.set(u.id,De(u.id,c)));let w=new Map;for(let u of a){let x=u.parent_node_id&&d.has(u.parent_node_id)&&u.parent_node_id!==u.id?u.parent_node_id:null;w.set(u.id,x)}let p=(u,x)=>{let C=u,H=new Set;for(;C&&!H.has(C);){if(x.has(C))return C;H.add(C),C=w.get(C)??null}return null},l=u=>{let x=[],C=u,H=new Set;for(;C&&!H.has(C);)x.push(C),H.add(C),C=w.get(C)??null;for(let A=x.length-1;A>=0;A--)if(n.has(x[A])&&r.has(x[A]))return x[A];return u},m=u=>{let x=u.map(O=>O.id),C=new Set(x),H=new Map,A=new Map;for(let O of u){let K=c.get(O.id)??[];if(r.has(O.id)&&!n.has(O.id)&&K.length>0){let U=m(K);A.set(O.id,U);let ne=ce(O.kind,O.status),de=Math.max(ne.width,U.width+Ae*2),ee=Math.max(ne.height,U.height+le+qe*2);H.set(O.id,{width:de,height:ee})}else{let U=ce(O.kind,O.status);H.set(O.id,{width:U.width,height:U.height})}}let B=[];for(let O of i.forwardEdges){let K=p(O.from,C),Q=p(O.to,C);K&&Q&&K!==Q&&B.push({from:K,to:Q})}let z=Ge(x,H,B,s);return{width:z.width,height:z.height,placements:z.placements,childScopes:A}},$=m(g),b=new Map,v=(u,x,C,H)=>{for(let[A,B]of u.placements){let z=d.get(A),O=r.has(A),K=O&&n.has(A),Q=x+B.x,U=C+B.y,ne=ce(z.kind,z.status),de={id:A,node:z,x:Q,y:U,width:B.width,height:B.height,rank:B.rank,order:B.order,isContainer:O,collapsed:K,depth:H,progress:f.get(A),visual:ne};b.set(A,de);let ee=u.childScopes.get(A);if(ee){let Re=Q+(B.width-ee.width)/2,Le=U+le+(B.height-le-ee.height)/2;v(ee,Re,Le,H+1)}}};v($,0,0,0);let S=Number.POSITIVE_INFINITY,T=Number.POSITIVE_INFINITY,E=Number.NEGATIVE_INFINITY,N=Number.NEGATIVE_INFINITY;for(let u of b.values())S=Math.min(S,u.x),T=Math.min(T,u.y),E=Math.max(E,u.x+u.width),N=Math.max(N,u.y+u.height);Number.isFinite(S)||(S=0,T=0,E=400,N=200);let X=[],Y=new Set;for(let u of i.forwardEdges){let x=l(u.from),C=l(u.to);if(x===C)continue;let H=b.get(x),A=b.get(C);if(!H||!A||H.isContainer&&!H.collapsed&&w.get(C)===x||A.isContainer&&!A.collapsed&&w.get(x)===C)continue;let B=`${x}\0${C}\0${u.kind}\0${u.condition??""}`;if(Y.has(B))continue;Y.add(B);let z=ve(u,H,A,s);X.push(z)}let _=fe(i.backEdges,l,b,s,{minX:S,minY:T,maxX:E,maxY:N}),D=S,G=T,F=E,V=N;for(let u of _)s==="LR"?(G=Math.min(G,u.laneCoord-24),V=Math.max(V,u.laneCoord+24),D=Math.min(D,u.spanStart-24),F=Math.max(F,u.spanEnd+24)):(D=Math.min(D,u.laneCoord-44),F=Math.max(F,u.laneCoord+44),G=Math.min(G,u.spanStart-24),V=Math.max(V,u.spanEnd+24));let P=ae-D,h=ae-G;for(let u of b.values())u.x+=P,u.y+=h;let k=[];for(let u of X){let x=b.get(u.sourceId),C=b.get(u.targetId);k.push(ve(u.edge,x,C,s))}let R=fe(i.backEdges,l,b,s,{minX:S+P,minY:T+h,maxX:E+P,maxY:N+h}),M=[],L=[];for(let u of b.values())u.isContainer&&!u.collapsed&&(c.get(u.id)?.length??0)>0?M.push(u):L.push(u);M.sort((u,x)=>u.depth-x.depth||u.id.localeCompare(x.id)),L.sort((u,x)=>u.rank-x.rank||u.order-x.order||u.id.localeCompare(x.id));let I=F+P,q=V+h,j=Math.max(480,Math.ceil(I+ae)),Z=Math.max(320,Math.ceil(q+ae));return{orientation:s,width:j,height:Z,bounds:{minX:0,minY:0,maxX:j,maxY:Z},nodes:L,containers:M,forwardEdges:k,backEdges:R,fas:i}}function ve(a,e,t,s){if(s==="LR"){let f=e.x+e.width,w=e.y+e.height/2,p=t.x,l=t.y+t.height/2,m=Math.max(32,Math.abs(p-f)*.45),$=`M ${y(f)} ${y(w)} C ${y(f+m)} ${y(w)}, ${y(p-m)} ${y(l)}, ${y(p)} ${y(l)}`;return{id:a.id,edge:a,sourceId:e.id,targetId:t.id,kind:a.kind,path:$,labelX:y((f+p)/2),labelY:y((w+l)/2-8),condition:a.condition}}let n=e.x+e.width/2,d=e.y+e.height,i=t.x+t.width/2,c=t.y,g=Math.max(28,Math.abs(c-d)*.45),r=`M ${y(n)} ${y(d)} C ${y(n)} ${y(d+g)}, ${y(i)} ${y(c-g)}, ${y(i)} ${y(c)}`;return{id:a.id,edge:a,sourceId:e.id,targetId:t.id,kind:a.kind,path:r,labelX:y((n+i)/2+8),labelY:y((d+c)/2),condition:a.condition}}function fe(a,e,t,s,n){let d=new Map;for(let l of a){let m=e(l.from),$=e(l.to),b=t.get(m),v=t.get($);if(!b||!v||m===$&&l.from!==l.to)continue;let S=`${m}\0${$}\0${l.id}`;d.has(S)||d.set(S,{edge:l,src:b,dst:v})}let i=[];for(let{edge:l,src:m,dst:$}of d.values()){let b=m.x+m.width/2,v=m.y+m.height/2,S=$.x+$.width/2,T=$.y+$.height/2;if(s==="LR"){let E=Math.min(b,S),N=Math.max(b,S);i.push({edge:l,src:m,dst:$,spanStart:E,spanEnd:N,spanLen:N-E,perpMid:(v+T)/2})}else{let E=Math.min(v,T),N=Math.max(v,T);i.push({edge:l,src:m,dst:$,spanStart:E,spanEnd:N,spanLen:N-E,perpMid:(b+S)/2})}}i.sort((l,m)=>Math.abs(l.spanLen-m.spanLen)>.001?l.spanLen-m.spanLen:Math.abs(l.spanStart-m.spanStart)>.001?l.spanStart-m.spanStart:l.edge.id.localeCompare(m.edge.id));let c=s==="LR"?(n.minY+n.maxY)/2:(n.minX+n.maxX)/2,g={upper:[],lower:[]},r=(l,m,$,b)=>l<b&&$<m,f=(l,m,$)=>{let b=m-re,v=$+re,S=g[l];for(let T=0;T<S.length;T++)if(!S[T].some(([N,X])=>r(b,v,N,X)))return T;return S.length},w=(l,m,$,b)=>{let v=$-re,S=b+re;for(;g[l].length<=m;)g[l].push([]);g[l][m].push([v,S])},p=[];for(let l of i){let m=l.perpMid<=c?"upper":"lower",$=m==="upper"?"lower":"upper",b=f(m,l.spanStart,l.spanEnd),v=f($,l.spanStart,l.spanEnd),S=v<b?$:m,T=S===m?b:v;w(S,T,l.spanStart,l.spanEnd);let E=Oe+T*Pe,N=Math.max(1,l.edge.max_traversals),X=`${l.edge.traversal_count}/${N}`,Y=He(l.edge.traversal_count,N);if(s==="LR"){let _=S==="upper"?n.minY-E:n.maxY+E,D=l.src.x+l.src.width*.52,G=S==="upper"?l.src.y:l.src.y+l.src.height,F=l.dst.x+l.dst.width*.48,V=S==="upper"?l.dst.y:l.dst.y+l.dst.height,P=l.src.id===l.dst.id,h=P?l.src.x+l.src.width*.72:D,k=P?l.dst.x+l.dst.width*.28:F,R=k>=h?1:-1,M=Math.min(18,Math.abs(k-h)/3,Math.abs(_-G)/2),L=_<G?-1:1,I=V>_?1:-1,q=[`M ${y(h)} ${y(G)}`,`L ${y(h)} ${y(_-L*M)}`,`Q ${y(h)} ${y(_)} ${y(h+R*M)} ${y(_)}`,`L ${y(k-R*M)} ${y(_)}`,`Q ${y(k)} ${y(_)} ${y(k)} ${y(_+I*M)}`,`L ${y(k)} ${y(V)}`].join(" ");p.push({id:l.edge.id,edge:l.edge,sourceId:l.src.id,targetId:l.dst.id,corridor:S,laneIndex:T,laneCoord:y(_),spanStart:y(Math.min(h,k)),spanEnd:y(Math.max(h,k)),path:q,badgeX:y((h+k)/2),badgeY:y(_),badgeText:X,severity:Y})}else{let _=S==="upper"?n.maxX+E:n.minX-E,D=S==="upper"?l.src.x+l.src.width:l.src.x,G=l.src.y+l.src.height*.52,F=S==="upper"?l.dst.x+l.dst.width:l.dst.x,V=l.dst.y+l.dst.height*.48,P=l.src.id===l.dst.id,h=P?l.src.y+l.src.height*.72:G,k=P?l.dst.y+l.dst.height*.28:V,R=k>=h?1:-1,M=_>D?1:-1,L=F>_?1:-1,I=Math.min(18,Math.abs(k-h)/3,Math.abs(_-D)/2),q=[`M ${y(D)} ${y(h)}`,`L ${y(_-M*I)} ${y(h)}`,`Q ${y(_)} ${y(h)} ${y(_)} ${y(h+R*I)}`,`L ${y(_)} ${y(k-R*I)}`,`Q ${y(_)} ${y(k)} ${y(_+L*I)} ${y(k)}`,`L ${y(F)} ${y(k)}`].join(" ");p.push({id:l.edge.id,edge:l.edge,sourceId:l.src.id,targetId:l.dst.id,corridor:S,laneIndex:T,laneCoord:y(_),spanStart:y(Math.min(h,k)),spanEnd:y(Math.max(h,k)),path:q,badgeX:y(_),badgeY:y((h+k)/2),badgeText:X,severity:Y})}}return p}function ke(a,e,t){let s=new Set,n=new Set,d=new Set,i=new Set;if(!a)return{selectedNodeId:null,highlightedNodeIds:s,highlightedEdgeIds:n,cycleNodeIds:d,cycleEdgeIds:i};let c=ye(e,t);s.add(a);let g=new Map,r=new Map;for(let p of c.forwardEdges){let l=g.get(p.to)??[];l.push(p),g.set(p.to,l);let m=r.get(p.from)??[];m.push(p),r.set(p.from,m)}let f=[a],w=new Set([a]);for(;f.length>0;){let p=f.shift();for(let l of g.get(p)??[])n.add(l.id),w.has(l.from)||(w.add(l.from),s.add(l.from),f.push(l.from))}for(let p of c.backEdges){let l=be(p.to,r),m=be(p.from,g),$=new Set;for(let b of l)m.has(b)&&$.add(b);if($.add(p.from),$.add(p.to),$.has(a)){i.add(p.id),n.add(p.id);for(let b of $)d.add(b),s.add(b);for(let b of c.forwardEdges)$.has(b.from)&&$.has(b.to)&&(i.add(b.id),n.add(b.id))}}return{selectedNodeId:a,highlightedNodeIds:s,highlightedEdgeIds:n,cycleNodeIds:d,cycleEdgeIds:i}}function be(a,e){let t=new Set([a]),s=[a];for(;s.length>0;){let n=s.shift();for(let d of e.get(n)??[]){let i=d.from===n?d.to:d.from;t.has(i)||(t.add(i),s.push(i))}}return t}function y(a){return Math.round(a*100)/100}var Fe=["run.created","run.status_changed","run.paused","run.resumed","run.completed","run.failed","run.aborted","run.rolled_back","graph.expanded","graph.patched","node.ready","node.claimed","node.progress","node.completed","node.failed","node.blocked","node.skipped","node.overridden","lease.expired","edge.traversed","cycle.reopened","cycle.budget_exhausted","gate.opened","gate.resolved","checkpoint.created"],oe=class{runId=null;lastSeq=0;source=null;reconnectTimer=null;attempt=0;disposed=!1;callbacks;constructor(e){this.callbacks=e}connect(e,t=0){this.disconnect(),this.disposed=!1,this.runId=e,this.lastSeq=Math.max(0,t),this.attempt=0,this.openStream("connecting")}getLastSeq(){return this.lastSeq}disconnect(){this.disposed=!0,this.clearReconnectTimer(),this.source&&(this.source.close(),this.source=null),this.runId=null,this.callbacks.onStateChange("disconnected")}clearReconnectTimer(){this.reconnectTimer!==null&&(window.clearTimeout(this.reconnectTimer),this.reconnectTimer=null)}openStream(e){if(this.disposed||!this.runId)return;this.clearReconnectTimer(),this.source&&(this.source.close(),this.source=null),this.callbacks.onStateChange(e);let t=this.lastSeq>0?`?after_seq=${this.lastSeq}`:"",s=`/api/runs/${encodeURIComponent(this.runId)}/stream${t}`,n=new EventSource(s);this.source=n;let d=i=>{if(this.disposed||this.source!==n||!i.data)return;let c;try{c=JSON.parse(i.data)}catch{return}let g=Number.parseInt(i.lastEventId,10),r=Number.isFinite(c.seq)?c.seq:Number.isFinite(g)?g:0;r>0&&r<=this.lastSeq||(r>this.lastSeq&&(this.lastSeq=r),this.callbacks.onEvent(c))};n.onopen=()=>{this.disposed||this.source!==n||(this.attempt=0,this.callbacks.onStateChange("connected"))},n.onmessage=d;for(let i of Fe)n.addEventListener(i,d);n.onerror=()=>{if(this.disposed||this.source!==n)return;n.close(),this.source=null,this.callbacks.onStateChange("reconnecting");let i=Math.min(1e3*2**Math.min(this.attempt,4),1e4);this.attempt+=1,this.reconnectTimer=window.setTimeout(()=>{this.reconnectTimer=null,this.openStream("reconnecting")},i)}}};var Ve=["pending","ready","in_progress","blocked","passed","failed","skipped"];var he=class{root;api;stream;runs=[];activeRunId=null;runStatus=null;runState=null;events=[];checkpoints=[];selectedNodeDetail=null;inspectedCheckpoint=null;diffCheckpointA="";diffCheckpointB="";diffDetailA=null;diffDetailB=null;streamState="disconnected";orientation="LR";collapsedSubgraphs=new Set;selectedNodeId=null;selectedAttempt=null;selectedGateId=null;pendingGateIdFromUrl=null;drawerOpen=!0;drawerTab="node";sidebarOpen=!1;tokenModalOpen=!1;rollbackModal=null;searchQuery="";statusFilter="all";agentFilter="";compartmentFilter="";eventTypeFilter="";eventNodeFilter="";eventSearchQuery="";gateOperatorName="operator";gateComment="";gateExtraBudget="0";checkpointLabelDraft="";budgetBumpAmount="1";budgetBumpEdgeId="";layout=null;viewport={x:24,y:24,scale:1};hasFittedCurrentRun=!1;isPanning=!1;panStartX=0;panStartY=0;panOrigX=0;panOrigY=0;traversingEdges=new Map;refreshTimer=null;toasts=[];nextToastId=1;busyAction=!1;constructor(e){this.root=e;let t=ge(window.location,window.sessionStorage,window.history);this.activeRunId=t.initialRunId,this.pendingGateIdFromUrl=t.initialGateId,this.api=new ie({token:t.token}),this.stream=new oe({onEvent:s=>this.handleStreamEvent(s),onStateChange:s=>{this.streamState=s,this.renderHeaderStatusOnly()}}),this.bindGlobalTimers(),this.renderShell(),this.bootstrap()}bindGlobalTimers(){window.setInterval(()=>{let e=document.querySelectorAll("[data-lease-expires]");for(let t of e){let s=t.dataset.leaseExpires;s&&(t.textContent=we(s))}},1e3),window.setInterval(()=>{let e=Date.now(),t=!1;for(let[s,n]of this.traversingEdges)n<=e&&(this.traversingEdges.delete(s),t=!0);t&&this.renderCanvas()},600)}async bootstrap(){await this.loadRuns(),!this.activeRunId&&this.runs.length>0&&(this.activeRunId=this.runs[0].run_id),this.activeRunId?await this.selectRun(this.activeRunId,{pushUrl:!1}):this.renderAll()}async loadRuns(){try{let e=await this.api.listRuns();this.runs=e.runs??[]}catch(e){this.showError(e,"Failed to load runs")}}async selectRun(e,t){if(this.activeRunId=e,this.selectedNodeId=null,this.selectedNodeDetail=null,this.selectedAttempt=null,this.inspectedCheckpoint=null,this.diffCheckpointA="",this.diffCheckpointB="",this.diffDetailA=null,this.diffDetailB=null,this.collapsedSubgraphs.clear(),this.hasFittedCurrentRun=!1,this.events=[],t?.pushUrl!==!1){let n=`/runs/${encodeURIComponent(e)}`;window.location.pathname!==n&&window.history.replaceState(null,"",n)}this.stream.disconnect(),await this.refreshActiveRun({initialLoad:!0});let s=this.events.reduce((n,d)=>Math.max(n,d.seq),0);this.stream.connect(e,s)}async refreshActiveRun(e){let t=this.activeRunId;if(t)try{let[s,n,d,i]=await Promise.all([this.api.getRun(t),this.api.getRunState(t).catch(()=>null),this.api.getEvents(t,{limit:300}),this.api.listCheckpoints(t)]);if(this.activeRunId!==t)return;this.runStatus=s,this.runState=n,this.events=d.events??[],this.checkpoints=i.checkpoints??[];let c=this.runs.findIndex(g=>g.run_id===t);if(c>=0?this.runs[c]={...this.runs[c],status:s.status,revision:s.revision,counts:s.counts,open_gate_count:s.open_gates?.length??0}:await this.loadRuns(),this.pendingGateIdFromUrl){let g=(s.open_gates??[]).find(r=>r.gate_id===this.pendingGateIdFromUrl);g&&(this.selectedGateId=g.gate_id,this.drawerOpen=!0,this.drawerTab="gate"),this.pendingGateIdFromUrl=null}else this.selectedGateId&&!(s.open_gates??[]).some(g=>g.gate_id===this.selectedGateId)&&(this.selectedGateId=s.open_gates?.[0]?.gate_id??null);this.selectedNodeId&&((s.nodes??[]).some(r=>r.id===this.selectedNodeId)?this.selectedNodeDetail=await this.api.getNodeDetail(t,this.selectedNodeId).catch(()=>null):(this.selectedNodeId=null,this.selectedNodeDetail=null)),this.recomputeLayout(),e?.initialLoad&&!this.hasFittedCurrentRun?(this.renderAll(),this.fitToScreen(),this.hasFittedCurrentRun=!0):this.renderAll()}catch(s){this.showError(s,`Failed to load run ${t}`)}}handleStreamEvent(e){this.events.some(t=>t.seq===e.seq)||(this.events.push(e),this.events.length>500&&(this.events=this.events.slice(-500))),(e.event_type==="edge.traversed"||e.event_type==="cycle.reopened"||e.event_type==="cycle.budget_exhausted")&&e.edge_id&&this.traversingEdges.set(e.edge_id,Date.now()+3600),this.refreshTimer!==null&&window.clearTimeout(this.refreshTimer),this.refreshTimer=window.setTimeout(()=>{this.refreshTimer=null,this.refreshActiveRun()},120)}recomputeLayout(){if(!this.runStatus){this.layout=null;return}this.layout=$e(this.runStatus.nodes??[],this.runStatus.edges??[],{orientation:this.orientation,collapsedSubgraphs:this.collapsedSubgraphs})}async selectNode(e){this.selectedNodeId=e,this.selectedAttempt=null,this.budgetBumpEdgeId="",this.drawerOpen=!0;let t=(this.runStatus?.nodes??[]).find(n=>n.id===e),s=(this.runStatus?.open_gates??[]).find(n=>n.node_id===e);if(t?.kind==="gate"&&s?(this.selectedGateId=s.gate_id,this.drawerTab="gate"):this.drawerTab="node",this.renderCanvas(),this.renderDrawer(),this.activeRunId)try{let n=await this.api.getNodeDetail(this.activeRunId,e);this.selectedNodeId===e&&(this.selectedNodeDetail=n,n.attempts.length>0&&(this.selectedAttempt=n.attempts[n.attempts.length-1].attempt),this.renderDrawer())}catch(n){this.showError(n,`Failed to load node ${e}`)}}clearSelection(){this.selectedNodeId&&(this.selectedNodeId=null,this.selectedNodeDetail=null,this.selectedAttempt=null,this.renderCanvas(),this.renderDrawer())}ensureTokenOrPrompt(){return this.api.hasToken()?!0:(this.tokenModalOpen=!0,this.renderModal(),this.toast("info","Enter the hub X-Organon-Token (or open via the launch URL ?token=...) to run operator controls."),!1)}async handleTogglePause(){if(!(!this.activeRunId||!this.runStatus||this.busyAction)&&this.ensureTokenOrPrompt()){this.busyAction=!0;try{this.runStatus.status==="paused"?(await this.api.resumeRun(this.activeRunId,this.gateOperatorName||"operator"),this.toast("success","Run resumed.")):(await this.api.pauseRun(this.activeRunId,this.gateOperatorName||"operator","Paused from live visualizer"),this.toast("success","Run paused.")),await this.refreshActiveRun()}catch(e){this.showError(e,"Pause/resume failed")}finally{this.busyAction=!1}}}async handleCreateCheckpoint(e){if(!this.activeRunId||this.busyAction||!this.ensureTokenOrPrompt())return;let t=(e??this.checkpointLabelDraft).trim()||`manual-${new Date().toISOString().replace(/[:.]/g,"-").slice(0,19)}`;this.busyAction=!0;try{let s=await this.api.createCheckpoint(this.activeRunId,t);this.checkpointLabelDraft="",this.toast("success",`Checkpoint "${s.label}" created at seq #${s.event_seq}.`),await this.refreshActiveRun()}catch(s){this.showError(s,"Create checkpoint failed")}finally{this.busyAction=!1}}async handleResolveGate(e,t){if(!this.activeRunId||this.busyAction||!this.ensureTokenOrPrompt())return;let s=this.gateOperatorName.trim()||"operator",n=Math.max(0,Number.parseInt(this.gateExtraBudget,10)||0);this.busyAction=!0;try{let d=await this.api.resolveGate(this.activeRunId,e,{decision:t,resolved_by:s,comment:this.gateComment.trim()||void 0,extra_cycle_budget:n>0?n:void 0});this.gateComment="",this.gateExtraBudget="0",this.toast("success",`Gate ${d.gate_id} resolved: ${d.status}.`),await this.refreshActiveRun()}catch(d){this.showError(d,"Gate resolution failed")}finally{this.busyAction=!1}}async handleNodeOverride(e,t){if(!this.activeRunId||this.busyAction||!this.ensureTokenOrPrompt())return;let s=Math.max(1,Number.parseInt(this.budgetBumpAmount,10)||1);this.busyAction=!0;try{await this.api.overrideNode(this.activeRunId,e,{action:t,actor:this.gateOperatorName.trim()||"operator",reason:`Operator ${t} via live visualizer`,edge_id:t==="bump_budget"&&this.budgetBumpEdgeId?this.budgetBumpEdgeId:void 0,extra_budget:t==="bump_budget"?s:void 0});let n={retry:`Retried node ${e}.`,release_lease:`Force-released lease on ${e}.`,bump_budget:`Increased cycle budget by +${s} on ${e}.`};this.toast("success",n[t]),await this.refreshActiveRun()}catch(n){this.showError(n,`Override (${t}) failed`)}finally{this.busyAction=!1}}async handleConfirmRollback(){if(!(!this.activeRunId||!this.rollbackModal||this.rollbackModal.submitting)&&this.ensureTokenOrPrompt()){this.rollbackModal.submitting=!0,this.renderModal();try{let{checkpoint:e,mode:t,reason:s}=this.rollbackModal,n=await this.api.rollbackRun(this.activeRunId,{checkpoint_id:e.checkpoint_id,mode:t,reason:s.trim()||`Rollback to ${e.label} from live visualizer`});this.rollbackModal=null,this.renderModal(),t==="fork"&&n.restored_run_id!==this.activeRunId?(this.toast("success",`Forked run ${n.restored_run_id} from ${e.label}.`),await this.loadRuns(),await this.selectRun(n.restored_run_id)):(this.toast("success",`Rolled back run to seq #${n.restored_to_seq} (rev ${n.new_revision}).`),await this.refreshActiveRun())}catch(e){this.rollbackModal&&(this.rollbackModal.submitting=!1,this.renderModal()),this.showError(e,"Rollback failed")}}}async inspectCheckpoint(e){if(this.activeRunId)try{this.inspectedCheckpoint=await this.api.getCheckpointDetail(this.activeRunId,e),this.renderDrawer()}catch(t){this.showError(t,"Failed to load checkpoint snapshot")}}async loadCheckpointDiff(){if(!this.activeRunId||!this.diffCheckpointA){this.diffDetailA=null,this.diffDetailB=null,this.renderDrawer();return}try{this.diffDetailA=await this.api.getCheckpointDetail(this.activeRunId,this.diffCheckpointA),this.diffCheckpointB&&this.diffCheckpointB!=="__live__"?this.diffDetailB=await this.api.getCheckpointDetail(this.activeRunId,this.diffCheckpointB):this.diffDetailB=null,this.renderDrawer()}catch(e){this.showError(e,"Failed to diff checkpoints")}}fitToScreen(){let e=this.root.querySelector("#canvas-stage");if(!e||!this.layout)return;let t=e.getBoundingClientRect();if(t.width<=0||t.height<=0)return;let s=(t.width-48)/Math.max(1,this.layout.width),n=(t.height-48)/Math.max(1,this.layout.height),d=pe(Math.min(s,n,1.15),.25,1.5),i=(t.width-this.layout.width*d)/2,c=(t.height-this.layout.height*d)/2;this.viewport={x:i,y:c,scale:d},this.applyViewportTransform()}zoomBy(e,t,s){let n=this.root.querySelector("#canvas-stage");if(!n)return;let d=n.getBoundingClientRect(),i=t??d.width/2,c=s??d.height/2,g=this.viewport.scale,r=pe(g*e,.2,2.5),f=r/g;this.viewport={scale:r,x:i-(i-this.viewport.x)*f,y:c-(c-this.viewport.y)*f},this.applyViewportTransform()}applyViewportTransform(){let e=this.root.querySelector("#graph-viewport-group");e&&e.setAttribute("transform",`translate(${this.viewport.x.toFixed(1)}, ${this.viewport.y.toFixed(1)}) scale(${this.viewport.scale.toFixed(3)})`);let t=this.root.querySelector("#zoom-level-label");t&&(t.textContent=`${Math.round(this.viewport.scale*100)}%`),this.renderMinimap()}renderShell(){this.root.innerHTML=`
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
    `,this.bindCanvasInteractions()}renderAll(){this.renderHeader(),this.renderGateBanner(),this.renderToolbar(),this.renderRunsSidebar(),this.renderCanvas(),this.renderDrawer(),this.renderModal(),this.renderToasts()}renderHeaderStatusOnly(){let e=this.root.querySelector("#sse-status-pill");if(!e)return;let{cls:t,label:s}=Se(this.streamState);e.className=`pill ${t}`,e.innerHTML=`<span class="pill-dot"></span>${o(s)}`}renderHeader(){let e=this.root.querySelector("#topbar");if(!e)return;let t=this.runStatus,s=Se(this.streamState),n=t?.status==="paused",d=t?.status==="completed"||t?.status==="failed"||t?.status==="aborted",i=this.runs.map(c=>{let g=c.run_id===this.activeRunId?"selected":"",r=c.counts?.passed??0,f=Object.values(c.counts??{}).reduce((w,p)=>w+p,0);return`<option value="${o(c.run_id)}" ${g}>${o(c.title)} (${o(c.status)} \xB7 ${r}/${f})</option>`}).join("");e.innerHTML=`
      <div class="topbar-left">
        <button id="btn-toggle-sidebar" class="btn btn-sm ${this.sidebarOpen?"btn-active":""}" title="Toggle Runs Sidebar">\u2630 Runs</button>
        <div class="brand">
          <span class="brand-mark">\u03A9</span>
          <span>Organon</span>
        </div>
        <select id="run-selector" class="run-select" aria-label="Select work-graph run">
          ${this.runs.length>0?i:'<option value="">No runs yet</option>'}
        </select>
        ${t?`<span class="pill ${xe(t.status)}"><span class="pill-dot"></span>${o(t.status)}</span>`:""}
        ${t?`<span class="pill pill-slate mono">rev ${t.revision}</span>`:""}
        ${t?.locked_topology?'<span class="pill pill-amber mono" title="Topology locked: graph_expand and graph_patch are forbidden">\u{1F512} Locked</span>':""}
      </div>

      <div class="topbar-right">
        <span id="sse-status-pill" class="pill ${s.cls}"><span class="pill-dot"></span>${o(s.label)}</span>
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
    `,e.querySelector("#btn-toggle-sidebar")?.addEventListener("click",()=>{this.sidebarOpen=!this.sidebarOpen,this.renderRunsSidebar(),this.renderHeader()}),e.querySelector("#run-selector")?.addEventListener("change",c=>{let g=c.target.value;g&&this.selectRun(g)}),e.querySelector("#btn-token-auth")?.addEventListener("click",()=>{this.tokenModalOpen=!0,this.renderModal()}),e.querySelector("#btn-pause-resume")?.addEventListener("click",()=>{this.handleTogglePause()}),e.querySelector("#btn-quick-checkpoint")?.addEventListener("click",()=>{this.handleCreateCheckpoint()}),e.querySelector("#btn-open-state")?.addEventListener("click",()=>{this.drawerOpen=!0,this.drawerTab="state",this.renderHeader(),this.renderDrawer()}),e.querySelector("#btn-open-timeline")?.addEventListener("click",()=>{this.drawerOpen=!0,this.drawerTab="timeline",this.renderHeader(),this.renderDrawer()}),e.querySelector("#btn-refresh-runs")?.addEventListener("click",()=>{this.loadRuns().then(()=>this.refreshActiveRun())})}renderGateBanner(){let e=this.root.querySelector("#gate-banner-slot");if(!e)return;let t=this.runStatus?.open_gates??[];if(t.length===0){e.innerHTML="";return}let s=t[0];e.innerHTML=`
      <div class="gate-banner" role="alert">
        <div class="gate-banner-info">
          <span class="pill pill-amber">\u2B21 ${t.length} OPEN HITL GATE${t.length>1?"S":""}</span>
          <strong class="mono">${o(s.node_id)}</strong>
          <span class="gate-banner-prompt">${o(s.prompt)}</span>
        </div>
        <div class="toolbar-group">
          <button id="btn-banner-open-gate" class="btn btn-sm btn-warn">Review &amp; Resolve Gate \u2192</button>
        </div>
      </div>
    `,e.querySelector("#btn-banner-open-gate")?.addEventListener("click",()=>{this.selectedGateId=s.gate_id,this.drawerOpen=!0,this.drawerTab="gate",this.renderDrawer()})}renderToolbar(){let e=this.root.querySelector("#toolbar");if(!e)return;let t=this.runStatus?.nodes??[],s=Array.from(new Set(t.map(r=>r.assigned_agent).filter(r=>!!r))).sort(),n=Array.from(new Set(t.map(r=>r.compartment).filter(r=>!!r))).sort(),d=t.filter(r=>r.kind==="subgraph"||t.some(f=>f.parent_node_id===r.id)).map(r=>r.id),i=this.runStatus?.active_cycles??[],c=[`<button class="chip ${this.statusFilter==="all"?"active":""}" data-status-chip="all">All (${t.length})</button>`,...Ve.map(r=>{let f=this.runStatus?.counts?.[r]??0;return`<button class="chip ${this.statusFilter===r?"active":""}" data-status-chip="${r}">${r} (${f})</button>`})].join("");e.innerHTML=`
      <div class="toolbar-group">
        <input id="filter-search" class="input" type="search" placeholder="Search node, agent, compartment\u2026" value="${o(this.searchQuery)}" style="width: 210px;" />
        <div class="filter-chips">${c}</div>
      </div>
      <div class="toolbar-group">
        <select id="filter-agent" class="select" aria-label="Filter by agent">
          <option value="">All agents</option>
          ${s.map(r=>`<option value="${o(r)}" ${this.agentFilter===r?"selected":""}>Agent: ${o(r)}</option>`).join("")}
        </select>
        <select id="filter-compartment" class="select" aria-label="Filter by compartment">
          <option value="">All compartments</option>
          ${n.map(r=>`<option value="${o(r)}" ${this.compartmentFilter===r?"selected":""}>Comp: ${o(r)}</option>`).join("")}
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
    `;let g=e.querySelector("#filter-search");g?.addEventListener("input",()=>{this.searchQuery=g.value,this.renderCanvas()}),e.querySelectorAll("[data-status-chip]").forEach(r=>{r.addEventListener("click",()=>{let f=r.dataset.statusChip;this.statusFilter=f,this.renderToolbar(),this.renderCanvas()})}),e.querySelector("#filter-agent")?.addEventListener("change",r=>{this.agentFilter=r.target.value,this.renderCanvas()}),e.querySelector("#filter-compartment")?.addEventListener("change",r=>{this.compartmentFilter=r.target.value,this.renderCanvas()}),e.querySelector("#btn-orientation")?.addEventListener("click",()=>{this.orientation=this.orientation==="LR"?"TB":"LR",this.recomputeLayout(),this.renderToolbar(),this.renderCanvas(),this.fitToScreen()}),e.querySelector("#btn-collapse-all")?.addEventListener("click",()=>{for(let r of d)this.collapsedSubgraphs.add(r);this.recomputeLayout(),this.renderCanvas(),this.fitToScreen()}),e.querySelector("#btn-expand-all")?.addEventListener("click",()=>{this.collapsedSubgraphs.clear(),this.recomputeLayout(),this.renderCanvas(),this.fitToScreen()})}renderRunsSidebar(){let e=this.root.querySelector("#runs-sidebar");if(!e||(e.classList.toggle("hidden",!this.sidebarOpen),!this.sidebarOpen))return;let t=this.runs.map(s=>{let n=s.run_id===this.activeRunId?"active":"",d=s.counts?.passed??0,i=Object.values(s.counts??{}).reduce((c,g)=>c+g,0);return`
          <button class="run-card ${n}" data-run-card="${o(s.run_id)}">
            <div class="run-card-title">${o(s.title)}</div>
            <div class="run-card-meta">
              <span class="pill ${xe(s.status)}">${o(s.status)}</span>
              <span class="mono">${d}/${i}</span>
            </div>
            <div class="run-card-meta" style="margin-top:4px;">
              <span class="mono">${o(s.run_id)}</span>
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
      `;return}let t=this.layout,s=this.runStatus.nodes??[],n=this.runStatus.edges??[],d=ke(this.selectedNodeId,s,n),i=!!d.selectedNodeId,c=this.statusFilter!=="all"||!!this.agentFilter||!!this.compartmentFilter||!!this.searchQuery.trim(),g=t.containers.map(m=>this.renderSubgraphContainerSvg(m,i,d.highlightedNodeIds)).join(""),r=t.forwardEdges.map(m=>this.renderForwardEdgeSvg(m,i,d)).join(""),f=t.backEdges.map(m=>this.renderBackEdgeSvg(m,i,d)).join(""),w=t.nodes.map(m=>this.renderNodeSvg(m,i,d,c&&!this.nodeMatchesFilters(m.node))).join(""),p=this.runStatus.counts?.passed??0,l=s.length;e.innerHTML=`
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
          <g class="layer-containers">${g}</g>
          <g class="layer-forward-edges">${r}</g>
          <g class="layer-back-edges">${f}</g>
          <g class="layer-nodes">${w}</g>
        </g>
      </svg>

      <div class="canvas-hud-top">
        <div class="hud-badge">
          <strong>${o(this.runStatus.title)}</strong>
          <span class="mono">${p}/${l} passed</span>
          <span class="mono">steps ${this.runStatus.total_steps}/${this.runStatus.max_total_steps}</span>
        </div>
        ${i?`<button id="btn-clear-highlight" class="btn btn-sm">Clear Selection (${o(this.selectedNodeId??"")}) \u2715</button>`:""}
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
    `,e.querySelectorAll("[data-node-id]").forEach(m=>{m.addEventListener("click",$=>{$.stopPropagation();let b=m.dataset.nodeId;b&&this.selectNode(b)})}),e.querySelectorAll("[data-toggle-subgraph]").forEach(m=>{m.addEventListener("click",$=>{$.stopPropagation();let b=m.dataset.toggleSubgraph;b&&(this.collapsedSubgraphs.has(b)?this.collapsedSubgraphs.delete(b):this.collapsedSubgraphs.add(b),this.recomputeLayout(),this.renderCanvas())})}),e.querySelectorAll("[data-back-edge-source]").forEach(m=>{m.addEventListener("click",$=>{$.stopPropagation();let b=m.dataset.backEdgeSource;b&&this.selectNode(b)})}),e.querySelector("#btn-zoom-in")?.addEventListener("click",()=>this.zoomBy(1.2)),e.querySelector("#btn-zoom-out")?.addEventListener("click",()=>this.zoomBy(1/1.2)),e.querySelector("#btn-fit-screen")?.addEventListener("click",()=>this.fitToScreen()),e.querySelector("#btn-clear-highlight")?.addEventListener("click",()=>this.clearSelection()),this.renderMinimap()}renderSubgraphContainerSvg(e,t,s){let n=this.selectedNodeId===e.id,d=t&&!s.has(e.id)&&!n,i=e.progress?`${e.progress.passed}/${e.progress.total} passed`:e.node.status;return`
      <g class="subgraph-container ${n?"selected":""} ${d?"dimmed":""}" data-node-id="${o(e.id)}">
        <rect class="subgraph-rect" x="${e.x}" y="${e.y}" width="${e.width}" height="${e.height}" rx="12" ry="12" />
        <rect class="subgraph-header-bg" x="${e.x+1}" y="${e.y+1}" width="${e.width-2}" height="34" rx="11" ry="11" />
        <text class="node-title" x="${e.x+14}" y="${e.y+22}">${o(W(e.node.title,34))}</text>
        <text class="node-sub" x="${e.x+e.width-102}" y="${e.y+22}" text-anchor="end">${o(i)}</text>
        <g class="subgraph-toggle-btn" data-toggle-subgraph="${o(e.id)}" transform="translate(${e.x+e.width-88}, ${e.y+7})">
          <rect x="0" y="0" width="76" height="22" rx="5" ry="5" />
          <text x="38" y="14.5" text-anchor="middle" fill="#cbd5e1" font-size="10.5" font-weight="600">\u2212 Collapse</text>
        </g>
      </g>
    `}renderForwardEdgeSvg(e,t,s){let n=s.cycleEdgeIds.has(e.id),d=s.highlightedEdgeIds.has(e.id),i=t&&!d,c=e.kind==="on_pass"?"url(#arrow-pass)":e.kind==="conditional"?"url(#arrow-cond)":"url(#arrow-forward)";return`
      <g>
        <path
          class="edge-forward edge-${o(e.kind)} ${n?"cycle-highlighted":d?"highlighted":""} ${i?"dimmed":""}"
          d="${e.path}"
          marker-end="${c}"
        />
        ${e.condition?`<text class="edge-cond-label" x="${e.labelX}" y="${e.labelY}" text-anchor="middle">${o(W(e.condition,24))}</text>`:""}
      </g>
    `}renderBackEdgeSvg(e,t,s){let n=s.cycleEdgeIds.has(e.id),d=s.highlightedEdgeIds.has(e.id),i=t&&!d,c=this.traversingEdges.has(e.id),g=Math.max(46,e.badgeText.length*7.5+16),r=20;return`
      <g class="back-edge-group">
        <path
          class="edge-back severity-${e.severity} ${n?"cycle-highlighted":d?"highlighted":""} ${i?"dimmed":""} ${c?"traversing":""}"
          d="${e.path}"
          marker-end="url(#arrow-back-${e.severity})"
        />
        <g
          class="cycle-badge severity-${e.severity}"
          data-back-edge-source="${o(e.sourceId)}"
          transform="translate(${e.badgeX-g/2}, ${e.badgeY-r/2})"
        >
          <title>Back-edge ${o(e.id)}: ${o(e.sourceId)} \u2192 ${o(e.targetId)} (${o(e.badgeText)})</title>
          <rect x="0" y="0" width="${g}" height="${r}" rx="10" ry="10" />
          <text x="${g/2}" y="13.5" text-anchor="middle">\u21BB ${o(e.badgeText)}</text>
        </g>
      </g>
    `}renderNodeSvg(e,t,s,n){let d=e.node,i=e.visual,c=this.selectedNodeId===e.id,g=s.cycleNodeIds.has(e.id),r=s.highlightedNodeIds.has(e.id),f=t&&!r,w=["node-group",`node-palette-${i.palette}`,i.pulse?"node-pulse":"",c?"selected":"",g&&!c?"cycle-highlighted":"",f?"dimmed":"",n?"filtered-out":""].filter(Boolean).join(" "),p=Be(i.shape,e.x,e.y,e.width,e.height),l=i.shape==="bar",m=l?e.x+e.width/2:e.x+14,$=l?"middle":"start",b=l?13:24,v=d.kind.toUpperCase(),S=d.attempt>0?`#${d.attempt}/${d.max_retries}`:"",T=e.isContainer&&e.collapsed&&e.progress?`${e.progress.passed}/${e.progress.total} passed`:"",E=i.showProgress&&!l?`
        <rect x="${e.x+14}" y="${e.y+e.height-14}" width="${e.width-28}" height="5" rx="2.5" fill="rgba(15,23,42,0.85)" />
        <rect x="${e.x+14}" y="${e.y+e.height-14}" width="${Math.round((e.width-28)*pe(d.progress_percent,0,100)/100)}" height="5" rx="2.5" fill="#38bdf8" />
        <text class="node-sub" x="${e.x+e.width-14}" y="${e.y+e.height-19}" text-anchor="end">${d.progress_percent}%</text>
      `:"",N=d.assigned_agent&&!l?(()=>{let Y=W(d.assigned_agent,14),_=Math.max(54,Y.length*6.2+14);return`
              <g transform="translate(${e.x+12}, ${e.y+e.height-32})">
                <rect class="node-agent-badge" x="0" y="0" width="${_}" height="16" rx="4" />
                <text class="node-agent-text" x="7" y="11">${o(Y)}</text>
              </g>
            `})():"",X=e.isContainer&&e.collapsed?`
        <g class="subgraph-toggle-btn" data-toggle-subgraph="${o(e.id)}" transform="translate(${e.x+e.width-76}, ${e.y+e.height-26})">
          <rect x="0" y="0" width="66" height="19" rx="4" />
          <text x="33" y="12.5" text-anchor="middle" fill="#67e8f9" font-size="10" font-weight="600">+ Expand</text>
        </g>
      `:"";return`
      <g class="${w}" data-node-id="${o(e.id)}">
        <title>${o(d.title)} (${o(d.id)}) \u2014 ${o(d.kind)} / ${o(d.status)}</title>
        ${p}
        <text class="node-kind-tag" x="${m}" y="${e.y+18}" text-anchor="${$}">
          ${o(v)}${d.compartment&&!l?` \xB7 ${o(W(d.compartment,10))}`:""}
        </text>
        ${!l&&S?`<text class="node-sub" x="${e.x+e.width-14}" y="${e.y+18}" text-anchor="end">${o(S)}</text>`:""}
        <text class="node-title ${i.strikethrough?"strikethrough":""}" x="${m}" y="${e.y+38}" text-anchor="${$}">
          ${o(W(d.title,b))}
        </text>
        <text class="node-sub" x="${m}" y="${e.y+54}" text-anchor="${$}">
          ${o(T||W(d.id,b))}
        </text>
        ${N}
        ${E}
        ${X}
      </g>
    `}renderMinimap(){let e=this.root.querySelector("#minimap-svg"),t=this.root.querySelector("#canvas-stage");if(!e||!t||!this.layout)return;let s=this.layout,n=196,d=126,i=Math.min((n-12)/Math.max(1,s.width),(d-12)/Math.max(1,s.height)),c=(n-s.width*i)/2,g=(d-s.height*i)/2,r=[...s.containers,...s.nodes].map($=>{let b=et($.node.status);return`<rect x="${(c+$.x*i).toFixed(1)}" y="${(g+$.y*i).toFixed(1)}" width="${Math.max(3,$.width*i).toFixed(1)}" height="${Math.max(2,$.height*i).toFixed(1)}" rx="1.5" fill="${b}" opacity="${$.isContainer&&!$.collapsed?"0.3":"0.9"}" />`}).join(""),f=t.getBoundingClientRect(),w=-this.viewport.x/this.viewport.scale*i+c,p=-this.viewport.y/this.viewport.scale*i+g,l=f.width/this.viewport.scale*i,m=f.height/this.viewport.scale*i;e.setAttribute("viewBox",`0 0 ${n} ${d}`),e.innerHTML=`
      ${r}
      <rect class="minimap-viewport" x="${w.toFixed(1)}" y="${p.toFixed(1)}" width="${Math.max(10,l).toFixed(1)}" height="${Math.max(8,m).toFixed(1)}" />
    `,e.onclick=$=>{let b=e.getBoundingClientRect(),v=$.clientX-b.left,S=$.clientY-b.top,T=(v-c)/i,E=(S-g)/i;this.viewport.x=f.width/2-T*this.viewport.scale,this.viewport.y=f.height/2-E*this.viewport.scale,this.applyViewportTransform()}}renderDrawer(){let e=this.root.querySelector("#inspector-drawer");if(!e||(e.classList.toggle("collapsed",!this.drawerOpen),!this.drawerOpen))return;let t=this.runStatus?.open_gates?.length??0;e.innerHTML=`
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
    `,e.querySelectorAll("[data-drawer-tab]").forEach(n=>{n.addEventListener("click",()=>{this.drawerTab=n.dataset.drawerTab,this.renderHeader(),this.renderDrawer()})}),e.querySelector("#btn-close-drawer")?.addEventListener("click",()=>{this.drawerOpen=!1,this.renderHeader(),this.renderDrawer()});let s=e.querySelector("#drawer-body");switch(this.drawerTab){case"node":this.renderNodeInspector(s);break;case"gate":this.renderGateDrawer(s);break;case"state":this.renderStateDrawer(s);break;case"timeline":this.renderTimelineDrawer(s);break}}renderNodeInspector(e){let t=this.selectedNodeDetail?.node??(this.runStatus?.nodes??[]).find(v=>v.id===this.selectedNodeId);if(!t){e.innerHTML=`
        <div class="section-card">
          <h3 class="section-title">Node Inspector</h3>
          <p style="margin:0;color:var(--text-secondary);">
            Click any node on the canvas to inspect its status, live lease countdown, acceptance criteria, attempt history, artifacts, and operator override controls.
          </p>
        </div>
      `;return}let s=this.selectedNodeDetail,n=s?.attempts??[],d=s?.artifacts??[],i=s?.events??[],c=s?.failure_context??t.last_error,g=(this.runStatus?.edges??[]).filter(v=>v.is_back_edge&&(v.from===t.id||v.to===t.id)),r=n.find(v=>v.attempt===this.selectedAttempt)??n[n.length-1]??null,f=Ke(n),w=Je(n,c),p=Qe(t.acceptance_criteria??[],f,w),l=Xe(n,c),m=Ue(t.validators??[],l),$=t.status==="failed"||t.status==="blocked",b=t.status==="in_progress";e.innerHTML=`
      <div class="section-card">
        <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
          <div>
            <div style="font-size:15px;font-weight:700;">${o(t.title)}</div>
            <div class="mono" style="font-size:11.5px;color:var(--text-muted);">${o(t.id)}</div>
          </div>
          <span class="pill ${Ze(t.status)}"><span class="pill-dot"></span>${o(t.status)}</span>
        </div>
        ${t.description?`<p style="margin:2px 0 0;color:var(--text-secondary);">${o(t.description)}</p>`:""}
        <div class="kv-grid" style="margin-top:4px;">
          <span class="kv-label">Kind</span>
          <span class="kv-value mono">${o(t.kind)}</span>
          <span class="kv-label">Attempt</span>
          <span class="kv-value mono">Attempt ${t.attempt} / ${t.max_retries}</span>
          ${t.compartment?`<span class="kv-label">Compartment</span><span class="kv-value"><span class="pill pill-cyan mono">${o(t.compartment)}</span></span>`:""}
          <span class="kv-label">Assigned Agent</span>
          <span class="kv-value mono">${o(t.assigned_agent||"\u2014")}</span>
          <span class="kv-label">Lease TTL</span>
          <span class="kv-value mono">
            ${t.lease_expires_at?`<span data-lease-expires="${o(t.lease_expires_at)}">${o(we(t.lease_expires_at))}</span>`:"No active lease"}
          </span>
          <span class="kv-label">Progress</span>
          <span class="kv-value mono">${t.progress_percent}% ${t.progress_summary?`\u2014 ${o(t.progress_summary)}`:""}</span>
        </div>
      </div>

      <div class="section-card">
        <h3 class="section-title">Manual Operator Overrides</h3>
        <div class="override-bar">
          <button id="btn-override-retry" class="btn btn-sm btn-warn" ${$?"":"disabled"}>
            \u21BB Retry Node
          </button>
          <button id="btn-override-release" class="btn btn-sm btn-danger" ${b?"":"disabled"}>
            \u2298 Force-Release Lease
          </button>
        </div>
        <div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap;margin-top:4px;">
          ${g.length>0?`
            <select id="sel-bump-edge" class="select" style="flex:1;min-width:120px;">
              <option value="">All node back-edges</option>
              ${g.map(v=>`<option value="${o(v.id)}" ${this.budgetBumpEdgeId===v.id?"selected":""}>${o(v.id)} (${v.traversal_count}/${v.max_traversals})</option>`).join("")}
            </select>
          `:""}
          <input id="inp-bump-amount" class="input mono" type="number" min="1" max="50" value="${o(this.budgetBumpAmount)}" style="width:62px;" aria-label="Extra cycle budget" />
          <button id="btn-override-budget" class="btn btn-sm btn-primary">+ Increase Cycle Budget</button>
        </div>
      </div>

      ${c?`
        <div class="section-card" style="border-color:var(--crimson-stroke);">
          <h3 class="section-title" style="color:var(--crimson-text);">Failure Diagnostics / Back-Edge Context</h3>
          <pre class="code-block">${o(JSON.stringify(c,null,2))}</pre>
        </div>
      `:""}

      ${m.length>0?`
        <div class="section-card">
          <h3 class="section-title">Code-Check Validators (${m.length})</h3>
          <ul class="criteria-list">
            ${m.map(v=>`
              <li class="criteria-item">
                <span class="pill ${v.state==="passed"?"pill-emerald":v.state==="failed"?"pill-crimson":"pill-slate"}">
                  ${v.state==="passed"?"\u2713 PASS":v.state==="failed"?"\u2715 FAIL":"\u25CB PENDING"}
                </span>
                <div style="min-width:0;flex:1;">
                  <div>
                    <span class="mono" style="font-weight:600;">${o(v.name)}</span>
                    <span class="pill pill-slate mono" style="margin-left:6px;">${o(v.kind)}</span>
                    ${v.durationMS!==void 0?`<span class="mono" style="font-size:11px;color:var(--text-muted);margin-left:6px;">${v.durationMS}ms</span>`:""}
                  </div>
                  ${v.target?`<div class="mono" style="font-size:11px;color:var(--text-secondary);margin-top:2px;word-break:break-all;">${o(v.target)}</div>`:""}
                  ${v.detail?`<div class="mono" style="font-size:11px;color:var(--crimson-text);margin-top:2px;word-break:break-word;">${o(v.detail)}</div>`:""}
                </div>
              </li>
            `).join("")}
          </ul>
        </div>
      `:""}

      <div class="section-card">
        <h3 class="section-title">Acceptance Criteria (${p.length})</h3>
        ${p.length===0?'<div style="color:var(--text-muted);">No acceptance criteria declared on this node.</div>':`
          <ul class="criteria-list">
            ${p.map(v=>`
              <li class="criteria-item">
                <span class="pill ${v.state==="passed"?"pill-emerald":v.state==="failed"?"pill-crimson":"pill-slate"}">
                  ${v.state==="passed"?"\u2713 PASS":v.state==="failed"?"\u2715 FAIL":"\u25CB PENDING"}
                </span>
                <div style="min-width:0;flex:1;">
                  <div>${o(v.criterion)}</div>
                  ${v.evidence?`<div class="mono" style="font-size:11px;color:var(--text-secondary);margin-top:2px;">${o(v.evidence)}</div>`:""}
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
            ${n.map(v=>`
              <button class="attempt-tab ${r?.attempt===v.attempt?"active":""}" data-attempt-num="${v.attempt}">
                Attempt ${v.attempt} [${o(v.status)}]
              </button>
            `).join("")}
          </div>
          ${r?je(r,i):""}
        `}
      </div>

      <div class="section-card">
        <h3 class="section-title">Artifacts (${d.length})</h3>
        ${d.length===0?'<div style="color:var(--text-muted);">No artifacts attached to this node yet.</div>':d.map(v=>Ye(v)).join("")}
      </div>
    `,e.querySelector("#btn-override-retry")?.addEventListener("click",()=>{this.handleNodeOverride(t.id,"retry")}),e.querySelector("#btn-override-release")?.addEventListener("click",()=>{this.handleNodeOverride(t.id,"release_lease")}),e.querySelector("#sel-bump-edge")?.addEventListener("change",v=>{this.budgetBumpEdgeId=v.target.value}),e.querySelector("#inp-bump-amount")?.addEventListener("input",v=>{this.budgetBumpAmount=v.target.value}),e.querySelector("#btn-override-budget")?.addEventListener("click",()=>{this.handleNodeOverride(t.id,"bump_budget")}),e.querySelectorAll("[data-attempt-num]").forEach(v=>{v.addEventListener("click",()=>{this.selectedAttempt=Number.parseInt(v.dataset.attemptNum??"1",10),this.renderDrawer()})}),this.bindCopyButtons(e)}renderGateDrawer(e){let t=this.runStatus?.open_gates??[];if(t.length===0){e.innerHTML=`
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
              <button class="attempt-tab ${i.gate_id===s.gate_id?"active":""}" data-select-gate="${o(i.gate_id)}">
                ${o(i.node_id)} (${o(i.gate_id.slice(0,10))})
              </button>
            `).join("")}
          </div>
        </div>
      `:""}

      <div class="section-card" style="border-color:var(--amber-stroke);">
        <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
          <strong class="mono">${o(s.node_id)}</strong>
          <span class="pill pill-amber">${o(s.status)}</span>
        </div>
        <div class="mono" style="font-size:11px;color:var(--text-muted);">
          Gate ID: ${o(s.gate_id)} \xB7 Opened ${o(J(s.created_at))}
        </div>
        <div style="padding:10px;border-radius:6px;background:rgba(15,23,42,0.85);border:1px solid var(--border-subtle);white-space:pre-wrap;">
          ${o(s.prompt)}
        </div>
        ${d.length>0?`
          <div>
            <div class="kv-label" style="margin-bottom:4px;">Referenced Artifacts</div>
            <div style="display:flex;flex-wrap:wrap;gap:4px;">
              ${d.map(i=>`<span class="pill pill-slate mono">${o(i)}</span>`).join("")}
            </div>
          </div>
        `:""}
        ${Object.keys(n).length>0?`
          <div>
            <div class="kv-label" style="margin-bottom:4px;">Gate Context</div>
            <pre class="code-block">${o(JSON.stringify(n,null,2))}</pre>
          </div>
        `:""}
      </div>

      <div class="section-card">
        <h3 class="section-title">Resolve Gate</h3>
        <div class="form-field">
          <label for="gate-operator">Resolved By</label>
          <input id="gate-operator" class="input" value="${o(this.gateOperatorName)}" placeholder="operator" />
        </div>
        <div class="form-field">
          <label for="gate-comment">Decision Comment / Revision Feedback</label>
          <textarea id="gate-comment" class="textarea" placeholder="Optional approval note or revision instructions\u2026">${o(this.gateComment)}</textarea>
        </div>
        <div class="form-field">
          <label for="gate-extra-budget">Extra Cycle Budget (optional, on revision)</label>
          <input id="gate-extra-budget" class="input mono" type="number" min="0" max="50" value="${o(this.gateExtraBudget)}" />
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
        ${n.length===0?'<div style="color:var(--text-muted);">No shared state keys recorded for this run.</div>':n.map(i=>{let c=s[i],g=c?c.conflict?`${c.reducer} (${c.conflict})`:c.reducer:"untyped",r=t[i];return`
                    <div class="state-entry">
                      <div class="state-entry-header">
                        <span class="state-key">${o(i)}</span>
                        <span class="reducer-badge">${o(g)}</span>
                      </div>
                      ${ue(r)}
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
                    <span class="event-type">${o(i.event_type)}</span>
                    ${i.node_id?`<span class="mono" style="color:var(--text-secondary);">(${o(i.node_id)})</span>`:""}
                  </span>
                  <span class="mono" style="color:var(--text-muted);font-size:11px;">${o(J(i.ts))}</span>
                </div>
                <pre class="code-block">${o(JSON.stringify(i.state_delta,null,2))}</pre>
              </div>
            `).join("")}
      </div>
    `}renderTimelineDrawer(e){let t=Array.from(new Set(this.events.map(r=>r.event_type))).sort(),s=Array.from(new Set(this.events.map(r=>r.node_id).filter(r=>!!r))).sort(),n=[...this.events].reverse().filter(r=>{if(this.eventTypeFilter&&r.event_type!==this.eventTypeFilter||this.eventNodeFilter&&r.node_id!==this.eventNodeFilter)return!1;let f=this.eventSearchQuery.trim().toLowerCase();return!(f&&!`${r.seq} ${r.event_type} ${r.actor_id} ${r.node_id??""} ${JSON.stringify(r.payload)}`.toLowerCase().includes(f))}),d=this.checkpoints.map(r=>`<option value="${o(r.checkpoint_id)}">#${r.event_seq} \u2014 ${o(r.label)} (${o(r.reason)})</option>`).join("");e.innerHTML=`
      <div class="section-card">
        <h3 class="section-title">Checkpoints (${this.checkpoints.length})</h3>
        <div style="display:flex;gap:6px;">
          <input id="inp-chk-label" class="input" style="flex:1;" placeholder="Checkpoint label (e.g. pre-refactor)" value="${o(this.checkpointLabelDraft)}" />
          <button id="btn-create-chk" class="btn btn-sm btn-primary">Create Checkpoint</button>
        </div>
        ${this.checkpoints.length===0?'<div style="color:var(--text-muted);">No checkpoints saved yet.</div>':[...this.checkpoints].reverse().map(r=>`
              <div class="checkpoint-item">
                <div class="event-header">
                  <strong>${o(r.label)}</strong>
                  <span class="pill pill-slate mono">seq #${r.event_seq} \xB7 ${o(r.reason)}</span>
                </div>
                <div class="mono" style="font-size:11px;color:var(--text-muted);">
                  ${o(r.checkpoint_id)} \xB7 ${o(J(r.created_at))}
                </div>
                <div class="checkpoint-actions">
                  <button class="btn btn-sm" data-inspect-chk="${o(r.checkpoint_id)}">Inspect Snapshot</button>
                  <button class="btn btn-sm btn-warn" data-rollback-chk="${o(r.checkpoint_id)}">Rollback / Fork\u2026</button>
                </div>
              </div>
            `).join("")}
        ${this.inspectedCheckpoint?`
          <div style="border-top:1px solid var(--border-subtle);padding-top:8px;">
            <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px;">
              <strong>Snapshot: ${o(this.inspectedCheckpoint.checkpoint.label)} (seq #${this.inspectedCheckpoint.snapshot.event_seq})</strong>
              <button id="btn-close-snapshot" class="btn btn-sm">\u2715</button>
            </div>
            <div class="kv-grid" style="margin-bottom:6px;">
              <span class="kv-label">Run Status</span>
              <span class="kv-value mono">${o(this.inspectedCheckpoint.snapshot.status)} (rev ${this.inspectedCheckpoint.snapshot.revision})</span>
              <span class="kv-label">Node Counts</span>
              <span class="kv-value mono">${o(We(this.inspectedCheckpoint.snapshot.counts))}</span>
            </div>
            <pre class="code-block">${o(JSON.stringify(this.inspectedCheckpoint.snapshot.state,null,2))}</pre>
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
          <input id="ev-search" class="input" style="flex:1;min-width:120px;" placeholder="Filter payload/actor\u2026" value="${o(this.eventSearchQuery)}" />
          <select id="ev-type-filter" class="select">
            <option value="">All types</option>
            ${t.map(r=>`<option value="${o(r)}" ${this.eventTypeFilter===r?"selected":""}>${o(r)}</option>`).join("")}
          </select>
          <select id="ev-node-filter" class="select">
            <option value="">All nodes</option>
            ${s.map(r=>`<option value="${o(r)}" ${this.eventNodeFilter===r?"selected":""}>${o(r)}</option>`).join("")}
          </select>
        </div>
        ${n.length===0?'<div style="color:var(--text-muted);">No matching events.</div>':n.slice(0,120).map(r=>`
              <div class="event-item">
                <div class="event-header">
                  <span>
                    <span class="event-seq">#${r.seq}</span>
                    <span class="event-type">${o(r.event_type)}</span>
                  </span>
                  <span class="mono" style="font-size:10.5px;color:var(--text-muted);">${o(J(r.ts))}</span>
                </div>
                <div class="mono" style="font-size:11px;color:var(--text-secondary);">
                  ${o(r.actor_type)}:${o(r.actor_id)}
                  ${r.node_id?` \xB7 node=${o(r.node_id)}`:""}
                  ${r.edge_id?` \xB7 edge=${o(r.edge_id)}`:""}
                </div>
                ${r.payload&&Object.keys(r.payload).length>0?`<details class="json-details"><summary>payload</summary><pre class="code-block">${o(JSON.stringify(r.payload,null,2))}</pre></details>`:""}
              </div>
            `).join("")}
      </div>
    `;let i=e.querySelector("#inp-chk-label");i?.addEventListener("input",()=>{this.checkpointLabelDraft=i.value}),e.querySelector("#btn-create-chk")?.addEventListener("click",()=>{this.handleCreateCheckpoint()}),e.querySelectorAll("[data-inspect-chk]").forEach(r=>{r.addEventListener("click",()=>{let f=r.dataset.inspectChk;f&&this.inspectCheckpoint(f)})}),e.querySelector("#btn-close-snapshot")?.addEventListener("click",()=>{this.inspectedCheckpoint=null,this.renderDrawer()}),e.querySelectorAll("[data-rollback-chk]").forEach(r=>{r.addEventListener("click",()=>{let f=r.dataset.rollbackChk,w=this.checkpoints.find(p=>p.checkpoint_id===f);w&&(this.rollbackModal={checkpoint:w,mode:"in_place",reason:"",submitting:!1},this.renderModal())})});let c=e.querySelector("#sel-diff-a"),g=e.querySelector("#sel-diff-b");c&&(c.value=this.diffCheckpointA,c.addEventListener("change",()=>{this.diffCheckpointA=c.value,this.loadCheckpointDiff()})),g&&(g.value=this.diffCheckpointB||"__live__",g.addEventListener("change",()=>{this.diffCheckpointB=g.value,this.loadCheckpointDiff()})),e.querySelector("#ev-search")?.addEventListener("input",r=>{this.eventSearchQuery=r.target.value,this.renderDrawer()}),e.querySelector("#ev-type-filter")?.addEventListener("change",r=>{this.eventTypeFilter=r.target.value,this.renderDrawer()}),e.querySelector("#ev-node-filter")?.addEventListener("change",r=>{this.eventNodeFilter=r.target.value,this.renderDrawer()})}renderCheckpointDiffView(){if(!this.diffDetailA)return'<div style="color:var(--text-muted);font-size:11.5px;">Select a base checkpoint to compare node statuses and shared state.</div>';let e=this.diffDetailA.snapshot,t=this.diffDetailB?this.diffDetailB.snapshot.nodes:this.runStatus?.nodes??[],s=this.diffDetailB?this.diffDetailB.snapshot.state:this.runState?.state??this.runStatus?.state??{},n=new Map(e.nodes.map(f=>[f.id,f])),d=new Map(t.map(f=>[f.id,f])),i=Array.from(new Set([...n.keys(),...d.keys()])).sort(),c=[];for(let f of i){let w=n.get(f),p=d.get(f);!w&&p?c.push(`<div class="diff-added mono">+ ${o(f)}: ${o(p.status)}</div>`):w&&!p?c.push(`<div class="diff-removed mono">- ${o(f)}: ${o(w.status)}</div>`):w&&p&&(w.status!==p.status||w.attempt!==p.attempt)&&c.push(`<div class="diff-changed mono">~ ${o(f)}: ${o(w.status)} (att ${w.attempt}) \u2192 ${o(p.status)} (att ${p.attempt})</div>`)}let g=Array.from(new Set([...Object.keys(e.state??{}),...Object.keys(s??{})])).sort(),r=[];for(let f of g){let w=JSON.stringify(e.state?.[f]),p=JSON.stringify(s?.[f]);w!==p&&r.push(`<div class="diff-changed mono">~ state.${o(f)}: ${o(w??"undefined")} \u2192 ${o(p??"undefined")}</div>`)}return c.length===0&&r.length===0?'<div style="color:var(--emerald-text);font-size:12px;">Snapshots are identical.</div>':`
      <div class="code-block" style="display:flex;flex-direction:column;gap:3px;">
        ${c.join("")}
        ${r.join("")}
      </div>
    `}renderModal(){let e=this.root.querySelector("#modal-slot");if(e){if(this.rollbackModal){let t=this.rollbackModal;e.innerHTML=`
        <div class="modal-backdrop" role="dialog" aria-modal="true">
          <div class="modal-card">
            <div class="modal-header">
              <span>Rollback / Fork from Checkpoint</span>
              <button id="btn-modal-cancel" class="btn btn-sm">\u2715</button>
            </div>
            <div style="color:var(--text-secondary);">
              Target checkpoint: <strong class="mono">${o(t.checkpoint.label)}</strong> (seq #${t.checkpoint.event_seq}).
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
              <input id="rb-reason" class="input" value="${o(t.reason)}" placeholder="Optional audit reason\u2026" />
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
              <input id="inp-hub-token" class="input mono" type="password" value="${o(this.api.getToken()??"")}" placeholder="Paste 64-char hex token from visualizer_url" />
            </div>
            <div class="modal-footer">
              <button id="btn-tok-cancel" class="btn">Cancel</button>
              <button id="btn-tok-save" class="btn btn-primary">Save to Session</button>
            </div>
          </div>
        </div>
      `;let t=()=>{this.tokenModalOpen=!1,this.renderModal()};e.querySelector("#btn-tok-close")?.addEventListener("click",t),e.querySelector("#btn-tok-cancel")?.addEventListener("click",t),e.querySelector("#btn-tok-save")?.addEventListener("click",()=>{let s=e.querySelector("#inp-hub-token")?.value.trim()??"";this.api.setToken(s||null);try{s?window.sessionStorage.setItem(te,s):window.sessionStorage.removeItem(te)}catch{}this.tokenModalOpen=!1,this.renderHeader(),this.renderModal(),this.toast("success",s?"Operator token saved in sessionStorage.":"Operator token cleared.")});return}e.innerHTML=""}}bindCopyButtons(e){e.querySelectorAll("[data-copy-text]").forEach(t=>{t.addEventListener("click",()=>{let s=t.dataset.copyText??"";s&&navigator.clipboard?.writeText&&navigator.clipboard.writeText(s).then(()=>this.toast("info","Copied to clipboard."),()=>this.toast("error","Clipboard write denied."))})})}toast(e,t){let s=this.nextToastId++;this.toasts.push({id:s,kind:e,message:t}),this.renderToasts(),window.setTimeout(()=>{this.toasts=this.toasts.filter(n=>n.id!==s),this.renderToasts()},4200)}showError(e,t){e instanceof se?this.toast("error",`${e.code}: ${e.message}`):e instanceof Error?this.toast("error",`${t}: ${e.message}`):this.toast("error",t)}renderToasts(){let e=this.root.querySelector("#toast-stack");e&&(e.innerHTML=this.toasts.map(t=>`<div class="toast toast-${t.kind}">${o(t.message)}</div>`).join(""))}};function Be(a,e,t,s,n){switch(a){case"rounded-rect":return`<rect class="node-shape" x="${e}" y="${t}" width="${s}" height="${n}" rx="10" ry="10" />`;case"compound-card":return`<rect class="node-shape" x="${e}" y="${t}" width="${s}" height="${n}" rx="10" ry="10" stroke-dasharray="6 4" />`;case"hexagon":return`<polygon class="node-shape" points="${[`${e+16},${t}`,`${e+s-16},${t}`,`${e+s},${t+n/2}`,`${e+s-16},${t+n}`,`${e+16},${t+n}`,`${e},${t+n/2}`].join(" ")}" />`;case"octagon":return`<polygon class="node-shape" points="${[`${e+15},${t}`,`${e+s-15},${t}`,`${e+s},${t+15}`,`${e+s},${t+n-15}`,`${e+s-15},${t+n}`,`${e+15},${t+n}`,`${e},${t+n-15}`,`${e},${t+15}`].join(" ")}" />`;case"bar":return`
        <rect class="node-shape" x="${e}" y="${t}" width="${s}" height="${n}" rx="6" ry="6" />
        <line x1="${e+8}" y1="${t+8}" x2="${e+8}" y2="${t+n-8}" stroke="currentColor" stroke-opacity="0.25" stroke-width="2" />
        <line x1="${e+s-8}" y1="${t+8}" x2="${e+s-8}" y2="${t+n-8}" stroke="currentColor" stroke-opacity="0.25" stroke-width="2" />
      `}}function je(a,e){let t=e.filter(s=>{let n=s.payload?.attempt;return n===a.attempt||!n&&s.ts>=a.started_at&&(!a.finished_at||s.ts<=a.finished_at)});return`
    <div style="display:flex;flex-direction:column;gap:8px;margin-top:4px;">
      <div class="kv-grid">
        <span class="kv-label">Status</span>
        <span class="kv-value mono">${o(a.status)}</span>
        <span class="kv-label">Agent</span>
        <span class="kv-value mono">${o(a.agent_id||"\u2014")}</span>
        <span class="kv-label">Started</span>
        <span class="kv-value mono">${o(J(a.started_at))}</span>
        ${a.finished_at?`<span class="kv-label">Finished</span><span class="kv-value mono">${o(J(a.finished_at))}</span>`:""}
        ${a.summary?`<span class="kv-label">Summary</span><span class="kv-value">${o(a.summary)}</span>`:""}
      </div>
      ${a.diagnostics&&Object.keys(a.diagnostics).length>0?`
        <div>
          <div class="kv-label" style="margin-bottom:3px;">Diagnostics</div>
          <pre class="code-block">${o(JSON.stringify(a.diagnostics,null,2))}</pre>
        </div>
      `:""}
      ${a.state_delta&&Object.keys(a.state_delta).length>0?`
        <div>
          <div class="kv-label" style="margin-bottom:3px;">State Delta</div>
          <pre class="code-block">${o(JSON.stringify(a.state_delta,null,2))}</pre>
        </div>
      `:""}
      ${t.length>0?`
        <div>
          <div class="kv-label" style="margin-bottom:4px;">Progress &amp; Logs (${t.length})</div>
          <div style="display:flex;flex-direction:column;gap:4px;">
            ${t.map(s=>`
              <div class="event-item">
                <div class="event-header">
                  <span><span class="event-seq">#${s.seq}</span> <span class="event-type">${o(s.event_type)}</span></span>
                  <span class="mono" style="font-size:10.5px;color:var(--text-muted);">${o(J(s.ts))}</span>
                </div>
                ${s.payload?.summary?`<div>${o(String(s.payload.summary))}</div>`:s.payload?.log_entry?`<div class="mono" style="font-size:11px;">${o(JSON.stringify(s.payload.log_entry))}</div>`:""}
              </div>
            `).join("")}
          </div>
        </div>
      `:""}
    </div>
  `}function Ye(a){let e=/^https?:\/\//i.test(a.uri_or_path);return`
    <div class="artifact-item">
      <div class="artifact-row">
        <span class="pill pill-cyan mono">${o(a.kind)}</span>
        <span class="mono" style="font-size:10.5px;color:var(--text-muted);">att #${a.attempt} \xB7 ${o(J(a.created_at))}</span>
      </div>
      <div class="artifact-row">
        ${e?`<a class="artifact-link mono" href="${o(a.uri_or_path)}" target="_blank" rel="noopener noreferrer">${o(a.uri_or_path)}</a>`:`<code style="word-break:break-all;">${o(a.uri_or_path)}</code>`}
        <button class="btn btn-sm" data-copy-text="${o(a.uri_or_path)}" title="Copy URI/path">Copy</button>
      </div>
      ${a.sha256?`
        <div class="artifact-row" style="font-size:11px;color:var(--text-secondary);">
          <span class="mono">sha256: ${o(a.sha256.slice(0,16))}\u2026</span>
          <button class="btn btn-sm" data-copy-text="${o(a.sha256)}" title="Copy full SHA-256">Copy SHA</button>
        </div>
      `:""}
    </div>
  `}function ue(a,e=0){if(a==null)return'<span class="json-leaf-null mono">null</span>';if(typeof a=="string")return`<span class="json-leaf-string mono">"${o(a)}"</span>`;if(typeof a=="number")return`<span class="json-leaf-number mono">${a}</span>`;if(typeof a=="boolean")return`<span class="json-leaf-bool mono">${String(a)}</span>`;if(Array.isArray(a))return a.length===0?'<span class="mono" style="color:var(--text-muted);">[]</span>':`
      <details class="json-details" ${e<1?"open":""}>
        <summary>Array(${a.length})</summary>
        <div style="padding-left:12px;border-left:1px solid var(--border-subtle);margin-top:3px;display:flex;flex-direction:column;gap:2px;">
          ${a.map((t,s)=>`<div><span style="color:var(--text-muted);">${s}:</span> ${ue(t,e+1)}</div>`).join("")}
        </div>
      </details>
    `;if(typeof a=="object"){let t=Object.entries(a);return t.length===0?'<span class="mono" style="color:var(--text-muted);">{}</span>':`
      <details class="json-details" ${e<1?"open":""}>
        <summary>Object(${t.length} keys)</summary>
        <div style="padding-left:12px;border-left:1px solid var(--border-subtle);margin-top:3px;display:flex;flex-direction:column;gap:2px;">
          ${t.map(([s,n])=>`<div><span style="color:#93c5fd;">${o(s)}:</span> ${ue(n,e+1)}</div>`).join("")}
        </div>
      </details>
    `}return`<span class="mono">${o(String(a))}</span>`}function Xe(a,e){let t=s=>{if(!s)return null;if(Array.isArray(s.validator_results))return s.validator_results;let n=s.diagnostics;return n&&Array.isArray(n.validator_results)?n.validator_results:null};for(let s=a.length-1;s>=0;s--){let n=t(a[s].diagnostics);if(n)return n}return t(e)??[]}function ze(a){return a?a.kind==="command"?[a.command??"",...a.args??[]].filter(Boolean).join(" "):a.kind==="shell"?a.command??"":a.kind==="file_contains"?a.path?`${a.path} (contains ${JSON.stringify(a.contains??"")})`:"":a.kind==="file_exists"?a.path??"":a.command??a.path??"":""}function Ue(a,e){let t=new Map;for(let s of e)t.set(s.name,s);return a.map((s,n)=>{let d=s.name||`validator_${n+1}`,i=t.get(d),c=s.kind||i?.kind||"shell",g=ze(s);if(!i)return{name:d,kind:c,state:"pending",target:g};let r=i.passed?void 0:[i.error,i.stderr?.trim()].filter(Boolean).join(" \u2014 ");return{name:d,kind:c,state:i.passed?"passed":"failed",target:g,durationMS:i.duration_ms,detail:r?W(r,240):void 0}})}function Ke(a){for(let e=a.length-1;e>=0;e--){let s=a[e].diagnostics?.criteria_results;if(Array.isArray(s))return s}return[]}function Je(a,e){let t=new Set,s=n=>{let d=n?.failing_criteria;if(Array.isArray(d))for(let i of d)typeof i=="string"&&t.add(i)};return s(e),a.length>0&&s(a[a.length-1].diagnostics),t}function Qe(a,e,t){let s=new Map;for(let i of e)s.set(i.criterion,i);let n=new Set,d=[];for(let i of a){n.add(i);let c=s.get(i);c?d.push({criterion:i,state:c.passed?"passed":"failed",evidence:c.evidence}):t.has(i)?d.push({criterion:i,state:"failed"}):d.push({criterion:i,state:"pending"})}for(let i of e)n.has(i.criterion)||d.push({criterion:i.criterion,state:i.passed?"passed":"failed",evidence:i.evidence});return d}function we(a){let e=Date.parse(a)-Date.now();if(!Number.isFinite(e))return a;if(e<=0)return"Expired";let t=Math.ceil(e/1e3),s=Math.floor(t/60),n=t%60;return s>0?`${s}m ${String(n).padStart(2,"0")}s remaining`:`${n}s remaining`}function J(a){let e=new Date(a);return Number.isNaN(e.getTime())?a:e.toISOString().replace("T"," ").slice(0,19)+"Z"}function We(a){return Object.entries(a).filter(([,e])=>e>0).map(([e,t])=>`${e}:${t}`).join(" \xB7 ")}function Se(a){switch(a){case"connected":return{cls:"pill-emerald",label:"SSE Live"};case"connecting":return{cls:"pill-cyan",label:"SSE Connecting"};case"reconnecting":return{cls:"pill-amber",label:"SSE Reconnecting"};default:return{cls:"pill-slate",label:"SSE Idle"}}}function Ze(a){switch(a){case"pending":return"pill-slate";case"ready":return"pill-cyan";case"in_progress":return"pill-blue";case"blocked":return"pill-amber";case"passed":return"pill-emerald";case"failed":return"pill-crimson";case"skipped":return"pill-dimmed"}}function xe(a){switch(a){case"running":return"pill-blue";case"waiting_gate":case"paused":return"pill-amber";case"completed":return"pill-emerald";case"failed":case"aborted":return"pill-crimson";default:return"pill-slate"}}function et(a){switch(a){case"ready":return"#22d3ee";case"in_progress":return"#3b82f6";case"blocked":return"#f59e0b";case"passed":return"#10b981";case"failed":return"#ef4444";case"skipped":return"#334155";default:return"#64748b"}}function W(a,e){return a.length<=e?a:`${a.slice(0,Math.max(1,e-1))}\u2026`}function pe(a,e,t){return Math.max(e,Math.min(t,a))}function o(a){return a.replace(/&/g,"&amp;").replace(/</g,"&lt;").replace(/>/g,"&gt;").replace(/"/g,"&quot;").replace(/'/g,"&#39;")}var Ee=document.getElementById("app");Ee&&new he(Ee);
