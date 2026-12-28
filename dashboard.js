'use strict'
const $=id=>document.getElementById(id)
let timer,busy=false,editing=false,paused=false
function element(tag,text){
 const e=document.createElement(tag)
 e.textContent=text
 return e
}
function line(title,detail){
 const row=element('article',''),info=element('div','')
 row.className='row'
 info.append(element('b',title),element('span',detail))
 row.append(info)
 return row
}
function jobs(target,items,empty,history=false){
 const list=$(target)
 list.replaceChildren()
 if(!items?.length){list.append(line(empty,''));return}
 for(const j of items){
  const detail=[j.Client,j.Op,j.State,j.Detail]
  if(j.Finished)detail.push(new Date(j.Finished*1000).toLocaleString())
  if(j.State==='Encoding')detail.push(j.Percent+'%')
  const row=line(j.File,detail.filter(Boolean).join(' · '))
  if(j.State==='Encoding'){
   const bar=document.createElement('progress')
   bar.max=100;bar.value=j.Percent;row.firstChild.append(bar)
  }
  function button(label,op){
   const b=element('button',label)
   if(op==='cancel')b.className='danger'
   b.onclick=()=>{if(op!=='cancel'||confirm('Cancel '+j.File+'? Retry from the client if needed.'))send(op,{ID:j.ID})}
   row.append(b)
  }
  if(!history&&['Checking','Encoding','Waiting'].includes(j.State)){
   if(j.State==='Waiting'&&j!==items[0])button('Move first','first')
   button('Cancel','cancel')
  }
  list.append(row)
 }
}
function render(x){
 const q=x.Jobs,apps=Object.entries(x.Clients)
 paused=q.Paused
 $('notice').textContent=x.Warning
 $('state').textContent=paused?'Paused':q.Active?.State||'Idle'
 $('pause').textContent=paused?'Resume queue':'Pause queue'
 $('count').textContent=q.Queue?.length||0
 $('clock').textContent=x.Time
 $('paired').textContent=apps.filter(([,a])=>a.Paired).length
 jobs('active',q.Active?[q.Active]:[],paused?'Queue paused':'No active job')
 jobs('waiting',q.Queue,'No jobs waiting')
 jobs('log',q.History,'No activity yet',true)
 $('apps').replaceChildren(...apps.map(([id,a])=>{
 const row=line(id,(a.Paired?'Paired':'Not paired')+' · '+a.Folders+' media folders')
 for(const [alias,path] of Object.entries(a.Roots||{}))row.firstChild.append(element('span',alias+' → '+path))
 row.firstChild.append(element('span','Finished → '+(a.Finished||'HTTPS transfer')))
 return row
 }))
 if(!apps.length)$('apps').append(line('No clients configured',''))
 const test=x.Benchmark
 $('state').textContent=test.Running?'Benchmarking':$('state').textContent
 $('stage').textContent=test.Stage||'Run when the queue is idle during conversion hours.'
 $('startTest').disabled=test.Running||paused||!!q.Active||!!q.Queue?.length
 $('stopTest').hidden=!test.Running
 $('results').replaceChildren(...(test.Results||[]).map(msg=>element('p',msg)))
 const source=$('source')
 const folders=apps.flatMap(([id,a])=>Object.keys(a.Roots||{}).map(root=>[id,root]))
 const key=JSON.stringify(folders)
 if(source.dataset.key!==key){
  source.dataset.key=key
  source.replaceChildren(new Option('Generated video',''),new Option('YouTube · Big Buck Bunny (4K, 60 fps)','youtube'),...folders.map(pair=>new Option(pair.join(' / '),JSON.stringify(pair))))
  source.onchange()
 }
 $('system').replaceChildren()
 for(const [name,value] of Object.entries({'Working directory':x.Work||'/var/cache/brokkrmedia','Encoding mode':x.Mode||'auto','Render device':x.Device,'Detected encoders':x.Encoders,'Plex activity check':x.Plex?'Enabled':'Disabled','Host time':x.Time})){
  $('system').append(element('span',name),element('b',value))
 }
 if(!editing){$('from').value=q.From;$('until').value=q.Until}
}
function signedIn(ok){
 $('login').hidden=ok
 $('logout').hidden=!ok
 document.querySelector('main').hidden=!ok
 if(!ok){
  editing=false
  delete $('source').dataset.key; $('sample').value=''
  for(const id of ['active','waiting','apps','log','system','results','stage','source'])$(id).replaceChildren()
 }
}
async function send(Op,data={}){
 if(busy){if(Op!=='status')setTimeout(()=>send(Op,data),150);return}
 busy=true;clearTimeout(timer)
 try{
  const r=await fetch('/admin',{method:'POST',headers:{'Content-Type':'application/json','X-Brokkr':'1'},body:JSON.stringify({Op,...data}),signal:AbortSignal.timeout(10000)})
  if(r.status===401||r.status===204){
   signedIn(false)
   $('error').textContent=Op==='login'?'Invalid dashboard password.':''
   return
  }
  if(!r.ok)throw Error(await r.text())
  const x=await r.json()
  if(Op==='register'){
   if(!window.opener||window.opener.closed)throw Error('Return to the app and reconnect.')
   window.opener.postMessage({type:'brokkr-approved',digest:data.Digest,cert:x.Certificate},registration.origin)
   $('approval').hidden=true
   window.close()
   return
  }
  signedIn(true)
  if(Op==='schedule'){editing=false;$('saved').textContent=x.Warning?'Hours changed in memory only.':'Hours saved.'}
  render(x)
 }catch(e){$($('login').hidden?'notice':'error').textContent=e.message||'Connection lost'}
 finally{busy=false;if($('login').hidden)timer=setTimeout(()=>send('status'),3000)}
}
for(const id of ['from','until']){
 for(let i=0;i<24;i++)$(id).add(new Option(String(i).padStart(2,'0')+':00',i))
 $(id).onchange=()=>{editing=true;$('saved').textContent=''}
}
document.querySelectorAll('nav button').forEach(b=>b.onclick=()=>{
 document.querySelectorAll('nav button').forEach(x=>x.classList.toggle('selected',x===b))
 document.querySelectorAll('section').forEach(x=>x.hidden=x.id!==b.dataset.page)
})
$('login').onsubmit=e=>{e.preventDefault();send('login',{Password:$('password').value});$('password').value=''}
$('schedule').onsubmit=e=>{e.preventDefault();send('schedule',{From:+$('from').value,Until:+$('until').value})}
$('logout').onclick=()=>send('logout')
$('pause').onclick=()=>send(paused?'resume':'pause')
let registration
if(location.hash==='#register'&&window.opener){
 window.addEventListener('message',e=>{
  if(e.source!==window.opener||registration||!e.origin.startsWith('https://')||e.data?.type!=='brokkr-request'||!/^[a-z][a-z0-9_-]{0,62}$/.test(e.data.id)||!/^[a-f0-9]{64}$/.test(e.data.digest))return
  registration={origin:e.origin,id:e.data.id,digest:e.data.digest}
  $('request').textContent='Connect '+registration.id+' from '+registration.origin+'?'
  $('approval').hidden=false
  $('approve').onclick=()=>send('register',{ID:registration.id,Digest:registration.digest})
  $('deny').onclick=()=>{window.opener.postMessage({type:'brokkr-denied'},e.origin);window.close()}
 })
 window.opener.postMessage({type:'brokkr-ready'},'*')
}
$('source').onchange=()=>{
 const file=$('source').value.startsWith('[')
 $('fileLabel').hidden=!file
 $('sample').required=file
}
$('bench').onsubmit=e=>{
 e.preventDefault()
 if($('source').value==='youtube')return send('benchmark',{YouTube:true})
 const [ID,Root]=JSON.parse($('source').value||'[]')
 send('benchmark',{ID,Root,Path:ID?$('sample').value:''})
}
$('stopTest').onclick=()=>send('stopBenchmark')
send('status')
