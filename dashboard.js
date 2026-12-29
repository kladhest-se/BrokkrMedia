'use strict'
const $=id=>document.getElementById(id)
let filter='',period='24h',chartTime=0,revision=0
let offset=0,openAccess=false,settings=null
let timer,busy=false,paused=false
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
let jobClients={},serverTime=0
function fileSize(bytes){
 const unit=Math.min(4,Math.max(0,Math.floor(Math.log2(bytes)/10)))
 return (bytes/1024**unit).toFixed(unit?2:0)+' '+['B','KiB','MiB','GiB','TiB'][unit]
}
function clockSpan(seconds){
 const t=Math.max(0,Math.round(seconds))
 return [Math.floor(t/3600),Math.floor(t/60)%60,t%60].map(n=>String(n).padStart(2,'0')).join(':')
}
function hostMeters(x){
 const box=$('hostMeters')
 box.replaceChildren()
 function meter(title,value,caption){
  const card=element('div',''),head=element('div','')
  head.className='row'
  const valid=Number.isFinite(value)
  head.append(element('b',title),element('span',valid?Math.round(value)+'%':'Unavailable'))
  card.append(head)
  if(valid){
   const bar=document.createElement('progress')
   bar.setAttribute('aria-label',title)
   bar.max=100;bar.value=value
   card.append(bar)
  }
  if(caption)card.append(element('small',caption))
  box.append(card)
 }
 meter('Host CPU',x.Usage?.CPU)
 const cards=(x.Cards||[]).filter(c=>c.ID&&c.Mode!=='cpu')
 for(const card of cards)meter('GPU activity',x.Usage?.GPUs?.[card.Label],card.Label)
 if(!cards.length)meter('GPU activity',null)
 const active=Object.values(x.Jobs?.Running||{}).filter(j=>j.State==='Encoding'&&!j.Detail?.startsWith('Verifying video and audio'))
 for(const j of active){
  const s=j.Encoding
  if(!s?.Engines?.Available&&!/vaapi|nvenc/.test(s?.Encoder||'')&&!s?.HardwareDecode)continue
  const label=active.length>1?j.File:'Current job · '+s.Encoder
  meter('Video encode',enginePercent(s,'Encode'),label)
  meter('Video decode',enginePercent(s,'Decode'),label)
 }
}
function enginePercent(stats,key){
 const engines=stats?.Engines
 return engines?.[key+'Available']?engines[key]:null
}
function jobMetrics(info,j){
 const verifying=j.Detail?.startsWith('Verifying video and audio')
 const s=verifying?j.Verification:j.Encoding
 const grid=element('div','')
 grid.className='jobMetrics'
 function stat(label,value){
  const cell=element('div','')
  cell.append(element('span',label),element('b',value))
  grid.append(cell)
 }
 if(j.Size>0)stat('Source',fileSize(j.Size))
 if(j.Output>0)stat('Output',fileSize(j.Output))
 else if(j.Encoding?.Bytes>0)stat('Written',fileSize(j.Encoding.Bytes))
 if(j.Started)stat(j.Finished?'Elapsed time':'Elapsed',clockSpan((j.Finished||serverTime)-j.Started))
 if(s){
  if(verifying)stat('Verifier',s.Verifier||'CPU')
  else stat('Video encoder',s.Encoder+(s.Fallback?' · CPU fallback':''))
  if(s.Engines?.Available){
   for(const key of ['Encode','Decode']){
    const value=enginePercent(s,key)
    stat(key+' engine',value==null?'Unavailable':value+'%')
   }
  }
  stat(verifying?'Verified':'Video time',clockSpan(s.Position)+' / '+clockSpan(s.Duration))
  if(s.FPS>0)stat('Frame rate',s.FPS.toFixed(1)+' fps')
  if(s.Speed>0){
   stat('Speed',s.Speed.toFixed(2)+'×')
   if(j.State==='Encoding'&&s.Position>0&&s.Duration>s.Position)stat('Est. remaining',clockSpan((s.Duration-s.Position)/s.Speed))
  }
 }
 if(grid.childElementCount)info.append(grid)
}
function jobs(target,items,empty,history=false){
 const list=$(target)
 const expanded=new Set([...list.querySelectorAll('details[open]')].map(d=>d.dataset.job))
 list.replaceChildren()
 if(!items?.length){list.append(line(empty,''));return}
 for(const j of items){
  const verifying=j.State==='Encoding'&&j.Detail?.startsWith('Verifying video and audio')
  const enc=j.Encoding?.Encoder||''
  const device=/vaapi/.test(enc)?'GPU (VAAPI)':/nvenc/.test(enc)?'GPU (NVENC)':enc==='copy'?'Stream copy':enc?'CPU':''
  const detail=[jobClients[j.Client]?.Name||j.Client,j.Op==='convert'?'':j.Op,verifying?'Verifying':j.State,verifying?j.Verification?.Verifier:j.State==='Encoding'?device:'',verifying?j.Detail.split('·').pop().trim():j.Detail]
  if(j.State!=='Encoding'&&j.Size>0)detail.push(fileSize(j.Size))
  if(j.Output>0)detail.push('Output '+fileSize(j.Output))
  if(j.Finished&&j.Started)detail.push(clockSpan(j.Finished-j.Started))
  if(j.Finished&&j.Encoding)detail.push(j.Encoding.Encoder)
  if(j.Finished)detail.push(new Date(j.Finished*1000).toLocaleString())
  if(j.State==='Waiting')detail[2]='Waiting #'+(settings.Queue.indexOf(j)+1)
  const row=line(j.File,detail.filter(Boolean).join(' · '))
  if(j.State==='Encoding'){
   const bar=document.createElement('progress')
   bar.setAttribute('aria-label',verifying?'Verification progress':'Encoding progress')
   bar.max=100;bar.value=verifying?parseInt(j.Detail.split('·').pop(),10):j.Percent;row.firstChild.append(bar)
   row.firstChild.className='encodingInfo'
   const s=verifying?j.Verification:j.Encoding
   const eta=s?.Speed>0&&s.Duration>s.Position&&s.Position>0?clockSpan((s.Duration-s.Position)/s.Speed)+' left':''
   const stats=element('details','')
   stats.dataset.job=j.ID
   stats.open=expanded.has(j.ID)
   stats.append(element('summary','Technical details'))
   jobMetrics(stats,j)
   row.firstChild.append(element('b',[bar.value+'%',s?.Speed>0&&s.Speed.toFixed(2)+'×',s?.FPS>0&&s.FPS.toFixed(1)+' fps',eta].filter(Boolean).join(' · ')))
   if(!verifying&&s?.Bytes>0&&s.Position>=30&&s.Duration>s.Position){
    const estimate=s.Bytes*s.Duration/s.Position
    const ratio=j.Size>0?' · '+(estimate/j.Size).toFixed(1)+'× source':''
    const size=element('small','Estimated output '+fileSize(estimate)+ratio)
    size.title='Based on the average output bitrate so far. Final size may vary.'
    if(j.Size>0&&estimate>2*j.Size)size.className='sizeWarning'
    row.firstChild.append(size)
   }
   if(stats.childElementCount>1)row.firstChild.append(stats)
  }
  row.classList.add('jobCard')
  const actions=element('div','')
  actions.className='jobActions'
  function button(label,op){
   const b=element('button',label)
   if(op==='cancel')b.className='danger'
   b.onclick=async()=>{if(op!=='cancel'||await confirmCancellation(j))send(op,{ID:j.ID})}
   actions.append(b)
  }
  if(!history&&['Checking','Encoding','Waiting'].includes(j.State)){
   if(j.State==='Waiting'&&j!==settings.Queue[0])button('Move first','first')
   button('Cancel','cancel')
   row.append(actions)
  }
  list.append(row)
 }
}
let recentEvents=[],eventSnapshot=''
function showEvents(){
 const level=$('severity').value,client=$('logClient').value
 const query=$('logSearch').value.toLowerCase().trim()
 const rows=recentEvents.filter(e=>[e.Message,e.Job,e.Client,e.Name,e.IP].join(' ').toLowerCase().includes(query)&&(!level||level===e.Level)&&(!client||client===e.Client))
 const snapshot=JSON.stringify(rows)
 if(snapshot===eventSnapshot)return
 eventSnapshot=snapshot
 $('events').replaceChildren(...rows.map(e=>{
  const row=line(e.Message,[new Date(e.At*1000).toLocaleString(),e.Name,e.IP,e.Job&&'Job '+e.Job].filter(Boolean).join(' · '))
  row.prepend(element('small',e.Level))
  row.dataset.level=e.Level
  return row
 }))
 if(!rows.length)$('events').append(line(recentEvents.length?'No matching events':'No events yet',''))
}
$('logSearch').oninput=showEvents
$('severity').onchange=$('logClient').onchange=showEvents
function render(x){
 jobClients=x.Clients;serverTime=x.ServerTime
 hostMeters(x)
 if(x.Events){
  recentEvents=x.Events
  const select=$('logClient'),current=select.value
  const names=new Map(recentEvents.filter(e=>e.Client).map(e=>[e.Client,e.Name]))
  for(const [id,a] of Object.entries(x.Clients))names.set(id,a.Name)
  const options=JSON.stringify([...names])
  if(select.dataset.options!==options){
   select.dataset.options=options
   select.replaceChildren(new Option('All clients',''),...[...names].map(([id,name])=>new Option(name,id)))
   select.value=names.has(current)?current:''
  }
  showEvents()
 }
 const q=x.Jobs,apps=Object.entries(x.Clients)
 paused=q.Paused
 $('notice').textContent=x.Warning
 const running=Object.values(q.Running||{})
 $('state').textContent=paused?'Paused':running.length?running.length+' / '+q.Parallel+' running':'Idle'
 settings=q
 const perms=q.Permissions
 $('permissionSummary').textContent=perms?.Enabled?[perms.Group||'Keep group','Folders '+perms.FolderMode,'Files '+perms.FileMode].join(' · '):'Disabled'
 settings.workerID=x.WorkerID
 settings.base=x.StorageRoot||''
 $('storageSummary').textContent=settings.base||'Individual paths'
 settings.cards=x.Cards||[]
 $('gpuSummary').textContent=(x.Selected||'Server default')+(x.Cards?.find(a=>a.ID===q.Accelerator)?.AMD?' · HEVC compatibility':'')+(q.Accelerator==='cpu'?' · '+(q.CPUPreset||'veryfast'):'')
 $('verifySummary').textContent='Verification · '+({hardware:'GPU with CPU fallback',quick:'Quick CPU',off:'Disabled'}[q.VerifyMode]||'Full CPU')
 $('workerBuild').textContent=[x.Version,x.Free&&fileSize(x.Free)+' free'].filter(Boolean).join(' · ')
 $('benchHistory').replaceChildren(...(q.Benchmarks||[]).map(b=>element('p',[new Date(b.At*1000).toLocaleString(),b.Device,b.Stage,...(b.Results||[])].join(' · '))))
 if(q.Limits?.Maintenance)$('state').textContent='Maintenance'
 $('delaySummary').textContent=(q.YouTubeDelay??120)+' seconds'
 $('limitSummary').textContent=q.Parallel===1?'1 job at a time':q.Parallel+' jobs at a time'
 const hour=h=>String(h).padStart(2,'0')+':00'
 $('hoursSummary').textContent=q.From===q.Until?'All day':hour(q.From)+' – '+hour(q.Until)+' · Worker time'
 openAccess=q.OpenAccess

 $('logout').hidden=openAccess
 $('openWarning').hidden=!openAccess
 $('accessState').textContent=openAccess?'Sign-in is off.':'Sign-in is required for admin.'
 $('total').textContent=x.Stats.Jobs
 $('sent').textContent=x.Stats.Sent
 $('failed').textContent=x.Stats.Failed
 $('bytes').textContent=(x.Stats.Output/1073741824).toFixed(2)+' GiB delivered'
 if(!$('jobs').hidden){
  const count=x.Matches??x.Stats.Jobs
  $('newer').disabled=offset===0
  $('older').disabled=offset+100>=count
  $('range').textContent=count?(offset+1)+'–'+Math.min(offset+100,count)+' of '+count:'No records'
 }
 if(x.Series){drawHistory(x.Series);chartTime=Date.now()}
 $('pause').textContent=paused?'Resume queue':'Pause queue'
 $('count').textContent=q.Queue?.length||0
 for(const button of document.querySelectorAll('[data-clear-waiting]'))button.disabled=!q.Queue?.length
 $('clock').textContent=x.Time
 $('paired').textContent=apps.filter(([,a])=>a.Paired).length
 jobs('active',running,paused?'Queue paused':'No active job')
 jobs('waiting',q.Queue,'No jobs waiting')
 if(!$('jobs').hidden){
  const search=$('findJob').value.trim().toLowerCase()
  const match=j=>j.File.toLowerCase().includes(search)
  const pending=(q.Queue||[]).filter(j=>j.State==='Waiting'&&match(j))
  const working=running.filter(match)
  $('working').hidden=filter!=='Working'&&(filter!==''||!working.length)
  $('pending').hidden=filter!=='Pending'&&(filter!==''||!pending.length)
  $('pastJobs').hidden=['Pending','Working'].includes(filter)
  jobs('working',working,'No matching jobs in progress')
  jobs('pending',pending,'No matching jobs waiting')
  jobs('log',q.History,'No matching records',true)
 }
 renderClients(apps,x.Certificate)
 const test=x.Benchmark
 renderTestStats(test)
 $('state').textContent=test.Running?'Benchmarking':$('state').textContent
 $('stage').textContent=test.Stage||'Run when the queue is idle during conversion hours.'
 $('startTest').disabled=test.Running||paused||!!running.length||!!q.Queue?.length
 $('stopTest').hidden=!test.Running
 $('results').replaceChildren(...(test.Results||[]).map(msg=>element('p',msg)))
 const source=$('source')
 const folders=Object.entries(x.Mappings||{}).flatMap(([id,roots])=>Object.keys(roots||{}).map(root=>[id,root]))
 const key=JSON.stringify(folders)
 if(source.dataset.key!==key){
  source.dataset.key=key
  source.replaceChildren(new Option('Generated video',''),new Option('YouTube · Big Buck Bunny (4K, 60 fps)','youtube'),...folders.map(pair=>new Option(pair.join(' / '),JSON.stringify(pair))))
  source.onchange()
 }
 $('system').replaceChildren()
 for(const [name,value] of Object.entries({'Base directory':x.BaseDir||'Individual paths',...(x.BaseDir?{'Queue directory':x.BaseDir+'/queue','Finished directory':x.BaseDir+'/finished'}:{}),'Working directory':x.Work||'/var/cache/brokkrmedia','Encoding mode':x.Mode||'auto','Transcoding device':x.Selected||x.Device,'Detected encoders':x.Encoders,'Host time':x.Time})){
  $('system').append(element('span',name),element('b',value))
 }
}
function signedIn(ok){
 $('login').hidden=ok
 $('logout').hidden=!ok
 document.querySelector('main').hidden=!ok
 if(!ok){
  $('clientKey').close()
  offset=0;settings=null;drawer.close();chartTime=0;$('findJob').value=''
  $('changePassword').reset()
  delete $('source').dataset.key; $('sample').value=''
  for(const id of ['working','pending','charts','active','waiting','apps','log','system','results','testStats','stage','source'])$(id).replaceChildren()
 }
}
const clientPanel=$('clientKey')
const accessLabels={convert:'Scan and transcode',scan:'Scan only',status:'Status only'}
let clientSnapshot='',clientSaving=false,clientID='',draftSecret=''
function renderClients(apps,certificate){
 const snapshot=JSON.stringify([apps,certificate])
 if(snapshot===clientSnapshot&&$('apps').childElementCount)return
 clientSnapshot=snapshot
 const cards=[]
 for(const [id,a] of apps){
  const card=element('button','')
  card.className='clientCard'
  const expiry=a.Expires?new Date(a.Expires*1000).toLocaleDateString():''
  card.append(element('b',a.Name),element('span',a.Expired?'Expired · '+expiry:expiry?'Expires · '+expiry:'No expiration'),element('span',accessLabels[a.Access]))
  card.append(element('span',(a.Version?a.Version+' · ':'')+'Last connected · '+(a.LastConnected?new Date(a.LastConnected*1000).toLocaleString():'No activity since startup')))
  card.onclick=()=>editClient(id,a,certificate)
  cards.push(card)
 }
 const add=element('button','')
 add.className='clientCard addClient'
 add.append(element('b','＋'),element('span','Add client'))
 add.onclick=()=>editClient('',{},certificate)
 $('apps').replaceChildren(...cards,add)
}
function randomHex(bytes){
 return Array.from(crypto.getRandomValues(new Uint8Array(bytes)),n=>n.toString(16).padStart(2,'0')).join('')
}
function editClient(id,a,certificate){
 const editing=!!id,name=$('clientName'),access=$('clientAccess'),expiry=$('clientExpiry')
 clientID=id||'client-'+randomHex(16)
 draftSecret=editing?'':randomHex(32)
 $('clientError').textContent=''
 $('keyTitle').textContent=editing?'Edit client':'Add client'
 $('cancelKey').textContent='Cancel'
 $('issued').hidden=editing
 $('clientForm').hidden=$('saveClient').hidden=false
 $('keyTools').hidden=!editing
 $('saveClient').textContent=editing?'Save changes':'Create client'
 $('keyHint').textContent=editing?(a.CanReveal?'Reveal the existing key or rotate it to replace it.':'This older key was stored as a hash. Rotate it to get a new key and update your client.'):'Creating this client activates the key and copies it to your clipboard.'
 $('showKey').hidden=!editing||!a.CanReveal
 $('showKey').textContent='Show key'
 $('showKey').onclick=()=>{
  if($('issued').hidden){clientAction('revealClient');return}
  $('issued').hidden=true
  $('keyValue').value=''
  $('showKey').textContent='Show key'
 }
 $('copyKey').textContent='Copy key'
 $('keyValue').value=editing?'':[clientID,certificate,draftSecret].join('.')
 $('saveClient').disabled=!editing&&!certificate
 if(!editing&&!certificate)$('clientError').textContent='Server certificate unavailable. Check server.der.'
 name.value=a.Name||''
 access.value=a.Access||'convert'
 const nextYear=new Date()
 nextYear.setUTCFullYear(nextYear.getUTCFullYear()+1)
 expiry.value=editing?(a.Expires?new Date(a.Expires*1000).toISOString().slice(0,10):''):nextYear.toISOString().slice(0,10)
 const initialExpiry=expiry.value
 access.onchange=()=>{$('clientHelp').textContent=({convert:'Check status, inspect media and submit conversion jobs.',scan:'Check status and inspect media without converting files.',status:'Check worker and job status without scanning or converting media.'})[access.value]}
 access.onchange()
 $('clientForm').onsubmit=e=>{
  e.preventDefault()
  if(!name.value.trim()){$('clientError').textContent='Enter a client name.';return}
  const Expires=editing&&expiry.value===initialExpiry?a.Expires:expiry.value?Date.parse(expiry.value+'T23:59:59Z')/1000:0
  if(Expires&&Expires<=Date.now()/1000){$('clientError').textContent='Select a future expiry date or clear it.';return}
  clientAction(editing?'editClient':'createClient',{Name:name.value.trim(),Access:access.value,Expires,Secret:draftSecret})
 }
 $('rotateKey').onclick=async()=>{if(await ask('Replace the current key immediately? Unsaved edits will be discarded.'))clientAction('rotateClient')}
 $('removeKey').onclick=async()=>{if(await ask('Remove this client and revoke its key? Media folders will stay in place.'))clientAction('revokeClient')}
 clientPanel.showModal()
 clientPanel.querySelector('.clientBody').scrollTop=0
 name.focus()
}
function toast(message,warning=false){
 const item=element('div',message)
 item.className=warning?'toast warning':'toast'
 $('toasts').append(item)
 setTimeout(()=>item.remove(),warning?10000:5000)
}
// Start the clipboard operation during the click for browsers that require
// user activation. Supply the actual key only after the server saves it.
async function copyIssuedKey(request,action){
 const saved=request.then(key=>key||null)
 let copied=false
 try{
  if(window.ClipboardItem&&navigator.clipboard?.write){
   const text=saved.then(key=>{
    if(!key)throw Error('Key not issued')
    return new Blob([key],{type:'text/plain'})
   })
   text.catch(()=>{})
   await navigator.clipboard.write([new ClipboardItem({'text/plain':text})])
  }else{
   const key=await saved
   if(!key)return
   await navigator.clipboard.writeText(key)
  }
  copied=true
 }catch{}
 if(await saved)toast(action+(copied?' API key copied to clipboard.':' Clipboard unavailable. Reopen the client and choose Show key to copy it.'),!copied)
}
function clientAction(op,fields={}){
 if(clientSaving)return
 $('clientError').textContent=''
 clientSaving=true
 clientPanel.inert=true
 const request=send(op,{ID:clientID,...fields})
 if(op==='createClient'||op==='rotateClient')copyIssuedKey(request,op==='createClient'?'Client created.':'Key rotated.')
}
clientPanel.oncancel=e=>{if(clientSaving)e.preventDefault()}
$('cancelKey').onclick=()=>clientPanel.close()

async function send(Op,data={}){
 const clientOp=['revealClient','createClient','editClient','rotateClient','revokeClient'].includes(Op)
 if(busy){if(Op==='status')return;await new Promise(resolve=>setTimeout(resolve,150));return send(Op,data)}
 refreshPending=false;busy=true;clearTimeout(timer)
 try{
  const requestRevision=revision
  const browsing=!$('jobs').hidden&&!['Pending','Working'].includes(filter)
  const Filter=browsing?filter:''
  const Period=!$('history').hidden&&Date.now()-chartTime>60000?period:''
  const r=await fetch('/admin',{method:'POST',headers:{'Content-Type':'application/json','X-Brokkr':'1'},body:JSON.stringify({Op,IncludeLogs:!$('logs').hidden,Offset:browsing?offset:0,Filter,Search:browsing?$('findJob').value.trim():'',Period,...data}),signal:AbortSignal.timeout(10000)})
  if(r.status===401||r.status===204){
   signedIn(false)
   $('error').textContent=Op==='login'?'Invalid username or password.':''
   return
  }
  if(!r.ok){
   const message=await r.text()
   throw Error(message)
  }
  const x=await r.json()
  if(Op==='revealClient'){
   $('keyValue').value=x.Key
   $('issued').hidden=false
   $('showKey').textContent='Hide key'
   $('issued').scrollIntoView({block:'nearest'})
   return
  }
  if(clientOp){
   clientPanel.close()
   refreshPending=true
   if(Op==='editClient')toast('Client saved.')
   if(Op==='revokeClient')toast('Client removed.')
   return x.Key
  }
  signedIn(true)
  if(requestRevision===revision)render(x)
  if(Op==='clearWaiting')toast(x.Warning||'Waiting jobs cleared. Clients will receive a cancellation.',!!x.Warning)
  if(editorOps.includes(Op)){
   if(Op==='schedule'&&x.Warning)throw Error(x.Warning)
   drawer.close()
   toast(Op==='changePassword'?'Password changed.':'Settings saved.')
  }
 }catch(e){
  const target=clientOp?'clientError':editorOps.includes(Op)&&drawer.open?'drawerError':$('login').hidden?'notice':'error'
  $(target).textContent=e.message||'Connection lost'
 }
 finally{if(clientOp){clientSaving=false;clientPanel.inert=false}if(editorOps.includes(Op))saving(false);busy=false;if($('login').hidden)timer=setTimeout(()=>send('status'),refreshPending?0:($("stopTest").hidden?3000:650))}
}
for(const id of ['from','until']){
 for(let i=0;i<24;i++)$(id).add(new Option(String(i).padStart(2,'0')+':00',i))
}
let refreshPending=false
function refresh(){
 revision++
 if(busy)refreshPending=true
 else send('status')
}
for(const group of [$('filters'),$('periods')]){
 group.onclick=e=>{
  if(e.target.tagName!=='BUTTON')return
  for(const b of group.children)b.setAttribute('aria-pressed',b===e.target)
  if(group.id==='filters'){filter=e.target.dataset.filter;offset=0}
  else {period=e.target.dataset.period;chartTime=0;$('charts').textContent='Loading…'}
  refresh()
 }
}
let findTimer
$('findJob').oninput=()=>{clearTimeout(findTimer);offset=0;findTimer=setTimeout(refresh,250)}
document.querySelectorAll('nav button').forEach(b=>b.onclick=()=>{
 document.querySelectorAll('nav button').forEach(x=>x.classList.toggle('selected',x===b))
 document.querySelectorAll('section').forEach(x=>x.hidden=x.id!==b.dataset.page)
 if(b.dataset.page==='history'&&chartTime)animateCharts()
 if(b.dataset.page==='logs'||b.dataset.page==='history'||b.dataset.page==='jobs')refresh()
})
$('login').onsubmit=e=>{e.preventDefault();send('login',{Username:$('username').value,Password:$('password').value});$('password').value=''}
const drawer=$('drawer')
const editorOps=['permissions','storage','youtubeDelay','accelerator','parallel','schedule','enableLogin','disableLogin','changePassword']
const titles={permissionForm:'File permissions',storageForm:'Data directory',ytTiming:'YouTube benchmark delay',deviceForm:'Transcoding device',limits:'Parallel jobs',schedule:'Conversion hours',access:'Dashboard sign-in',changePassword:'Change password'}
const tabs=[...document.querySelectorAll('#settings .subtabs button')]
tabs.forEach((tab,i)=>{
 tab.onclick=()=>{
  for(const item of tabs){
   item.setAttribute('aria-selected',item===tab)
   item.tabIndex=item===tab?0:-1
   $(item.getAttribute('aria-controls')).hidden=item!==tab
  }
  $('settingsStatus').textContent=''
 }
 tab.onkeydown=e=>{
  const index={ArrowLeft:i-1,ArrowRight:i+1,Home:0,End:tabs.length-1}[e.key]
  if(index===undefined)return
  e.preventDefault()
  const next=tabs[(index+tabs.length)%tabs.length]
  next.focus();next.click()
 }
})
for(let i=1;i<=8;i++)$('parallel').add(new Option(i,i))
$('authMode').onchange=()=>{
 const off=$('authMode').value==='open'
 $('accessHelp').classList.toggle('danger',off)
 $('accessHelp').textContent=off?'Anyone who can reach the dashboard can view paths, manage jobs and change settings. Only use this on a trusted network.':'Sign in with the admin account to access the dashboard.'
}
$('gpuChoice').onchange=()=>{
 const card=settings.cards.find(c=>c.ID===$('gpuChoice').value)
 $('amdHint').hidden=!card?.AMD
 $('cpuPreset').closest('label').firstChild.textContent=card?.ID==='cpu'||card?.Mode==='cpu'?'CPU encoding preset':'CPU fallback preset'
}
document.querySelectorAll('[data-edit]').forEach(button=>button.onclick=()=>{
 const id=button.dataset.edit
 for(const key of Object.keys(titles))$(key).hidden=key!==id
 if(id==='deviceForm'){
  $('verifyMode').value=settings.VerifyMode||'cpu'
  $('verifyMode').onchange=()=>{
   const hint={hardware:'Falls back to full CPU verification.',quick:'Later errors can go undetected.',off:'Only metadata and transfer checks remain.'}[$('verifyMode').value]
   $('verifyHint').hidden=!hint
   $('verifyHint').textContent=hint||''
  }
  $('verifyMode').onchange()
  $('cpuPreset').value=settings.CPUPreset||'veryfast'
  $('gpuChoice').replaceChildren(...settings.cards.map(card=>{
   const backend=card.ID&&card.ID!=='cpu'?' · '+card.Mode.toUpperCase():''
   const option=new Option(card.Label+backend+(card.Available?'':' · Unavailable'),card.ID)
   option.disabled=!card.Available
   return option
  }))
  $('gpuChoice').value=settings.cards.some(a=>a.Available&&a.ID===settings.Accelerator)?settings.Accelerator:'cpu'
  $('gpuChoice').onchange()
 }
 const perms=settings.Permissions||{}
 $('setPermissions').value=perms.Enabled?'on':'off'
 $('mediaGroup').value=perms.Group||''
 $('folderMode').value=perms.FolderMode||'770'
 $('fileMode').value=perms.FileMode||'660'
 $('setPermissions').onchange()
 $('dataDirectory').value=settings.base||'/opt/brokkrmedia/data'
 previewWorker()
 $('ytDelay').value=settings.YouTubeDelay??120
 $('parallel').value=settings.Parallel||1
 const l=settings.Limits||{}
 $('cores').value=l.Cores||0
 $('clientSlots').value=l.ClientSlots||0
 $('maintenance').checked=!!l.Maintenance
 $('protectPlex').checked=!!l.ProtectPlex
 $('hardwareDecode').checked=!!l.HardwareDecode
 $('from').value=settings.From
 $('until').value=settings.Until
 $('authMode').value=openAccess?'open':'required'
 $('authMode').onchange()
 $('drawerTitle').textContent=titles[id]
 $('saveDrawer').setAttribute('form',id)
 $('drawerError').textContent=$('settingsStatus').textContent=''
 drawer.showModal()
 $(id).querySelector('select,input:not([hidden])').focus()
})
function saving(value){
 for(const id of ['saveDrawer','cancelDrawer','closeDrawer'])$(id).disabled=value
}
$('closeDrawer').onclick=$('cancelDrawer').onclick=()=>drawer.close()
drawer.oncancel=e=>{if($('saveDrawer').disabled)e.preventDefault()}
drawer.onclose=()=>{closePicker();$('changePassword').reset()}
let folderRequest
function closePicker(){
 folderRequest?.abort()
 $('folderPicker').hidden=true
 $('browseButton').setAttribute('aria-expanded','false')
}
async function browseStorage(path=''){
 folderRequest?.abort()
 const controller=folderRequest=new AbortController()
 const list=$('folderList'),status=$('folderStatus'),select=$('selectFolder')
 $('folderPicker').hidden=false
 $('browseButton').setAttribute('aria-expanded','true')
 $('folderPath').textContent=path||'Server locations'
 $('folderUp').disabled=select.disabled=true
 select.hidden=!path
 list.replaceChildren()
 status.textContent='Loading folders…'
 const timer=setTimeout(()=>controller.abort('timeout'),12000)
 try{
  const r=await fetch('/admin',{method:'POST',headers:{'Content-Type':'application/json','X-Brokkr':'1'},body:JSON.stringify({Op:'browseStorage',Path:path}),signal:controller.signal})
  if(!r.ok)throw Error(await r.text())
  const page=await r.json()
  if(controller.signal.aborted)return
  $('folderUp').disabled=!path
  $('folderUp').onclick=()=>browseStorage(page.Parent)
  select.disabled=!path
  select.onclick=()=>{
   $('dataDirectory').value=page.Path
   previewWorker()
   closePicker()
   $('dataDirectory').focus()
  }
  status.textContent=page.Folders.length?'':path?'No subfolders':'No accessible locations. Enter a path manually.'
  for(const folder of page.Folders){
   const button=element('button',path?folder.slice(path.length+1):folder)
   button.type='button'
   button.onclick=()=>browseStorage(folder)
   list.append(button)
  }
  list.scrollTop=0
 }catch(err){
  if(controller.signal.reason==='timeout')status.textContent='Folder timed out. Check the mount and retry.'
  else if(!controller.signal.aborted)status.textContent=err.message
 }finally{clearTimeout(timer)}
}
$('browseButton').onclick=()=> $('folderPicker').hidden?browseStorage():closePicker()
$('locations').onclick=()=>browseStorage()
$('closePicker').onclick=()=>{closePicker();$('browseButton').focus()}
function saveSetting(op,data){
 if($('saveDrawer').disabled)return
 $('drawerError').textContent=''
 saving(true)
 send(op,data)
}
$('setPermissions').onchange=()=>{
 for(const id of ['mediaGroup','folderMode','fileMode'])$(id).disabled=$('setPermissions').value==='off'
}
$('permissionForm').onsubmit=e=>{
 e.preventDefault()
 saveSetting('permissions',{Permissions:{Enabled:$('setPermissions').value==='on',Group:$('mediaGroup').value.trim(),FolderMode:$('folderMode').value,FileMode:$('fileMode').value}})
}
function previewWorker(){
 const path=$('dataDirectory').value.trim().replace(/\/+$/,'')
 $('workerPath').textContent=path.endsWith('/'+settings.workerID)?path:path+'/'+settings.workerID
}
$('dataDirectory').oninput=previewWorker
$('storageForm').onsubmit=e=>{e.preventDefault();saveSetting('storage',{Path:$('dataDirectory').value.trim()})}
$('schedule').onsubmit=e=>{e.preventDefault();saveSetting('schedule',{From:+$('from').value,Until:+$('until').value})}
$('deviceForm').onsubmit=e=>{e.preventDefault();saveSetting('accelerator',{ID:$('gpuChoice').value,CPUPreset:$('cpuPreset').value,VerifyMode:$('verifyMode').value})}
$('ytTiming').onsubmit=e=>{e.preventDefault();saveSetting('youtubeDelay',{YouTubeDelay:+$('ytDelay').value})}
 $('limits').onsubmit=e=>{e.preventDefault();saveSetting('parallel',{Parallel:+$('parallel').value,Limits:{Cores:+$('cores').value,ClientSlots:+$('clientSlots').value,ProtectPlex:$('protectPlex').checked,HardwareDecode:$('hardwareDecode').checked,Maintenance:$('maintenance').checked}})}
$('changePassword').onsubmit=e=>{
 e.preventDefault()
 const NewPassword=$('newPassword').value
 if(NewPassword!==$('repeatPassword').value){$('drawerError').textContent='New passwords do not match.';return}
 saveSetting('changePassword',{Password:$('current').value,NewPassword})
}
$('access').onsubmit=e=>{
 e.preventDefault()
 const disable=$('authMode').value==='open'
 if(disable===openAccess){drawer.close();return}
 saveSetting(disable?'disableLogin':'enableLogin',{})
}
$('older').onclick=()=>{if(!busy){offset+=100;send('status')}}
$('newer').onclick=()=>{if(!busy){offset=Math.max(0,offset-100);send('status')}}
$('logout').onclick=()=>send('logout')
for(const button of document.querySelectorAll('[data-clear-waiting]')){
 button.onclick=async()=>{
  if(await confirmCancellation())send('clearWaiting')
 }
}
$('pause').onclick=()=>send(paused?'resume':'pause')
$('copyKey').onclick=async()=>{
 try{await navigator.clipboard.writeText($('keyValue').value);$('copyKey').textContent='Copied'}
 catch{$('keyValue').select();$('copyKey').textContent='Copy selected text manually'}
}
$('closeKey').onclick=()=>$('clientKey').close()
$('clientKey').onclose=()=>{$('keyValue').value='';draftSecret='';clientID=''}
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
// Treat a backdrop click like Escape, including any unsaved-edit or busy guards.
{
 let pressed
 function outside(e){
  const d=e.target
  if(!(d instanceof HTMLDialogElement)||!d.open)return
  const r=d.getBoundingClientRect()
  if(r.right>=document.documentElement.clientWidth-1 && r.left>0 &&
     (e.clientX<r.left||e.clientY<r.top||e.clientY>=r.bottom))return d
 }
 document.addEventListener('pointerdown',e=>{pressed=outside(e)},true)
 document.addEventListener('click',e=>{
  const d=pressed
  pressed=null
  if(!d||outside(e)!==d)return
  if(d.requestClose)d.requestClose()
  else if(d.dispatchEvent(new Event('cancel',{cancelable:true})))d.close()
 },true)
}

const chartObserver=new IntersectionObserver(entries=>{
 for(const entry of entries){
  if(!entry.isIntersecting)continue
  entry.target.classList.add('playing')
  chartObserver.unobserve(entry.target)
 }
},{threshold:.15})
function animateCharts(){
 chartObserver.disconnect()
 for(const card of $('charts').children){
  card.classList.remove('playing')
  card.classList.add('waitingChart')
  chartObserver.observe(card)
 }
}
$('replayStats').onclick=animateCharts

function historyRing(title,unit,parts){
 const card=element('article',''),legend=element('div',''),ring=element('div','')
 card.className='breakdown'
 ring.className='ring'
 const total=parts.reduce((sum,[,n])=>sum+n,0)
 const svg=document.createElementNS('http://www.w3.org/2000/svg','svg')
 svg.setAttribute('viewBox','0 0 100 100')
 svg.setAttribute('aria-hidden','true')
 legend.append(element('small',title))
 let offset=0
 for(const [label,n,color] of parts){
  const row=element('div','')
  row.style.setProperty('--swatch',color)
  row.append(element('span',label),element('b',n.toLocaleString()))
  legend.append(row)
  if(!n)continue
  const arc=document.createElementNS(svg.namespaceURI,'circle')
  const share=100*n/total
  for(const [attr,value] of Object.entries({cx:50,cy:50,r:43,pathLength:100,stroke:color,'stroke-dasharray':share+' 100','stroke-dashoffset':-offset}))arc.setAttribute(attr,value)
  svg.append(arc)
  offset+=share
 }
 ring.append(svg,element('b',total.toLocaleString()),element('span',total?unit:'No data'))
 card.append(ring,legend)
 $('charts').append(card)
}
function drawHistory(data){
 const panel=$('charts')
 chartObserver.disconnect()
 panel.replaceChildren()
 if(!data.length){panel.textContent='No history for this period.';return}
 const total=key=>data.reduce((sum,x)=>sum+(x[key]||0),0)
 const sent=total('Sent'),failed=total('Failed')
 historyRing('Job outcomes','jobs',[
  ['Sent',sent,'#83dfae'],['Failed',failed,'#ff9487'],['Other',total('Jobs')-sent-failed,'#b4a1ff']
 ])
 const cpu=data.map(x=>x.CPU).filter(Number.isFinite)
 historyRing('Average CPU by interval','intervals',[
  ['Below 25%',cpu.filter(n=>n<25).length,'#6ae1e8'],
  ['25% to <75%',cpu.filter(n=>n>=25&&n<75).length,'#b4a1ff'],
  ['75% and above',cpu.filter(n=>n>=75).length,'#ffc180']
 ])
 const stamp=t=>new Date(t*1000).toLocaleString(undefined,{month:'short',day:'numeric',hour:'2-digit',minute:'2-digit'})
 const bytes=n=>n>=1073741824?(n/1073741824).toFixed(2)+' GiB':(n/1048576).toFixed(1)+' MiB'
 const names=[...new Set(data.flatMap(x=>Object.keys(x.GPUs||{})))].sort()
 if(!names.length)names.push('GPU busy')
 const metrics=Object.entries({Jobs:'Recorded jobs',Sent:'Successful transfers',Failed:'Failed jobs',Bytes:'Delivered',CPU:'Host CPU'})
 for(const title of names)metrics.push(['GPU',title])
 for(const [key,title] of metrics){
  const read=x=>key==='GPU'?x.GPUs?.[title]:x[key]
  const usage=key==='CPU'||key==='GPU'
  const values=data.map(read).filter(n=>n!=null)
  const max=usage?100:Math.max(1,...values)
  const sum=values.reduce((a,b)=>a+b,0)
  const format=n=>n==null?'No data':usage?n.toFixed(1)+'%':key==='Bytes'?bytes(n):n.toLocaleString()
  const card=element('article',''),bars=element('div',''),axis=element('div','')
  card.style.setProperty('--delay',panel.childElementCount%2*90+'ms')
  bars.className='bars '+key
  axis.className='row axis'
  card.append(element('small',title),element('strong',!values.length?'Unavailable':usage?format(sum/values.length)+' avg · '+format(Math.max(...values))+' peak':format(sum)))
  const hint=usage?'Average and peak of interval averages':'Total for selected period'
  const detail=element('span',hint)
  for(const x of data){
   const bar=element('button','')
   const text=stamp(x.Start)+' – '+stamp(x.End)+' · '+format(read(x))
   bar.setAttribute('aria-label',text)
   bar.onfocus=bar.onmouseenter=bar.onclick=()=>detail.textContent=text
   bar.onblur=bar.onmouseleave=()=>detail.textContent=hint
   if(read(x)!=null){
    const fill=element('i','')
    fill.style.setProperty('--wave',400*bars.childElementCount/data.length+'ms')
    fill.style.height=(100*read(x)/max)+'%'
    bar.append(fill)
   }
   bars.append(bar)
  }
  axis.append(element('span',stamp(data[0].Start)),element('span',stamp(data.at(-1).End)))
  card.append(bars,axis,detail)
  panel.append(card)
 }
 if(!chartTime)animateCharts()
}

function renderTestStats({Live:s,Running}) {
 const box=$('testStats')
 box.replaceChildren()
 function bar(label,value){
  const p=element('progress','')
  p.max=100
  p.setAttribute('aria-label',label)
  if(value!=null)p.value=value
  return p
 }
 if(!s?.Duration){
  if(Running)box.append(bar('Preparing benchmark'))
  return
 }
 const speed=s.Media/s.Elapsed
 const percent=s.Verified?100:Math.min(99,Math.floor(100*s.Media/s.Duration))
 const eta=Running&&!s.Verified&&speed>0&&s.Media<s.Duration?' · About '+Math.ceil((s.Duration-s.Media)/speed)+' s left':''
 const title=element('b',percent+'% · '+s.Media.toFixed(1)+' / '+s.Duration.toFixed(1)+' s of video'+eta)
 const grid=element('div','')
 grid.className='testGrid'
 function stat(label,text,value){
  const item=element('div','')
  item.append(element('span',label),element('strong',text))
  if(value>=0)item.append(bar(label,value))
  grid.append(item)
 }
 function meter(label,value){
  stat(label,value>=0?value.toFixed(1)+'%':'Unavailable',value)
 }
 const peak=Running?'':'Peak '
 meter(peak+'FFmpeg CPU · host share',Running?s.CPU:s.PeakCPU)
 meter(peak+s.GPUName,Running?s.GPU:s.PeakGPU)
 const ram=Running?s.RAM:s.PeakRAM
 stat(peak+'FFmpeg memory',ram>0?ram.toFixed(0)+' MiB':'Unavailable')
 stat('Frames',s.Frames+' · '+(s.Frames/s.Elapsed).toFixed(1)+' fps')
 stat('Encoding time',s.Elapsed.toFixed(1)+' s · '+speed.toFixed(2)+'×')
 stat('Output',s.MiB.toFixed(2)+' MiB')
 box.append(title,bar('Encoding progress',percent),grid)
}

function confirmCancellation(job){
 return confirmInDrawer(job?'Cancel job':'Clear waiting jobs',job?.File,job?
  'This stops the selected job. You can retry it from the requesting client.':
  'This cancels all waiting scans and conversions for every client, including hidden results. Running jobs will continue. Media files and job history will be kept.',
  job?'Keep job':'Keep jobs',true)
}
function confirmInDrawer(action,subject,message,back='Cancel',danger=false){
 return new Promise(resolve=>{
  const panel=element('dialog',''),head=element('div',''),body=element('div',''),foot=element('footer','')
  panel.className='actionDrawer'
  panel.setAttribute('aria-labelledby','actionTitle')
  head.className=foot.className='row'
  body.className='drawerBody'
  const title=element('h2',action+'?')
  title.id='actionTitle'
  const close=element('button','×'),keep=element('button',back)
  close.setAttribute('aria-label','Close')
  keep.autofocus=true
  close.onclick=keep.onclick=()=>panel.close()
  head.append(title,close)
  if(subject)body.append(element('b',subject))
  body.append(element('p',message))
  const confirm=element('button',action)
  confirm.className=danger?'danger':'primary'
  confirm.onclick=()=>panel.close('yes')
  foot.append(keep,confirm)
  panel.append(head,body,foot)
  panel.onclose=()=>{panel.remove();resolve(panel.returnValue==='yes')}
  document.body.append(panel)
  panel.showModal()
 })
}

function ask(message){
 return new Promise(resolve=>{
  const d=element('dialog',''),cancel=element('button','Cancel'),ok=element('button','Confirm')
  d.className='confirmAction'
  cancel.autofocus=true
  cancel.onclick=()=>d.close()
  ok.onclick=()=>d.close('yes')
  d.onclose=()=>{d.remove();resolve(d.returnValue==='yes')}
  d.append(element('p',message),cancel,ok)
  document.body.append(d)
  d.showModal()
 })
}

let updateTimer,updateTarget='',updateBusy=false
function channelInfo(){
 const dev=$('updateChannel').value==='developer'
 $('channelHint').textContent=dev?'Development builds may be unstable.':'Latest published release. Pre-releases are excluded.'
 $('buildLink').href='https://github.com/kladhest-se/BrokkrMedia/'+(dev?'commits/main/':'releases')
 $('buildHistory').replaceChildren()
 $('buildResult').textContent=''
 $('buildStatus').textContent='Check for updates to see the latest build.'
}
function buildTimeline(x){
 const list=$('buildHistory')
 const key='brokkrHistory.'+$('updateChannel').value
 let data=x.Commit?x:null
 try{
  if(data)localStorage.setItem(key,JSON.stringify({Commit:x.Commit,Channel:x.Channel,Version:x.Version,History:x.History}))
  else data=JSON.parse(localStorage.getItem(key))
 }catch{}
 list.replaceChildren()
 const rows=data?.History?.slice?.(0,10)||[]
 const developer=data?.Channel==='developer'
 if(data?.Commit&&!rows.length)rows.push({Ref:developer?data.Commit:data.Version})
 if(x.Installed&&!rows.some(r=>r.Ref===x.Installed||(!developer&&data.Commit===x.Installed&&r.Ref===data.Version)))rows.push({Ref:x.Installed})
 for(const row of rows){
  const current=row.Ref===x.Installed||(!developer&&data?.Commit===x.Installed&&row.Ref===data?.Version)
  const li=element('li',''),title=element('b','')
  if(current)li.className='current'
  title.append(element('code',/^[0-9a-f]{40}$/.test(row.Ref)?row.Ref.slice(0,10):row.Ref))
  if(row.Date)title.append(element('time',row.Date.slice(0,10)))
  title.append(element('span',current?'Installed':developer?'Development':'Stable'))
  li.append(title)
  if(row.Notes)li.append(element('div',row.Notes.trim()))
  list.append(li)
 }
}
const progressPanel=$('updateProgress')
$('hideProgress').onclick=$('progressClose').onclick=()=>progressPanel.close()
$('showProgress').onclick=()=>progressPanel.showModal()
function updateProgress(title,message,running){
 $('progressTitle').textContent=title
 if($('progressMessage').textContent!==message)$('progressMessage').textContent=message
 $('progressBar').hidden=$('progressHint').hidden=$('showProgress').hidden=!running
}
async function updateBuild(Op){
 clearTimeout(updateTimer)
 const channel=$('updateChannel'),status=$('buildStatus'),install=$('installBuild')
 const Name=channel.value,ID=updateTarget
 channel.disabled=$('checkBuild').disabled=true
 install.hidden=true
 if(Op==='installUpdate'){
  $('progressBuild').textContent=channel.selectedOptions[0].text+' · '+ID.slice(0,10)
  updateProgress('Updating BrokkrMedia','Requesting update…',true)
  progressPanel.showModal()
 }
 if(Op==='checkUpdate')status.textContent='Checking GitHub…'
 try{
  const response=await fetch('/admin',{method:'POST',headers:{'Content-Type':'application/json','X-Brokkr':'1'},body:JSON.stringify({Op,Name,ID}),signal:AbortSignal.timeout(16000)})
  if(!response.ok)throw Error(await response.text())
  const x=await response.json()
  $('installedBuild').textContent=x.Installed.slice(0,10)||'Local build'
  $('buildPlatform').textContent=(x.Platform||'').replace(/^linux/,'Linux')
  buildTimeline(x)
  $('buildResult').textContent=(x.Status||'').replace(/^Installed (developer|release) · ([a-f0-9]{40})$/,(_,channel,sha)=>'Installed '+sha.slice(0,10))
  if(!x.Busy&&x.Status?.startsWith('Update failed')){
   $('buildResult').textContent='Last dashboard update failed.'+x.Status.slice('Update failed.'.length)
  }
  const tracking=updateBusy||Op==='installUpdate'
  if(x.Busy){
   updateProgress('Updating BrokkrMedia',$('buildResult').textContent||'Update requested',true)
   if(!tracking){
    $('progressBuild').textContent=''
    if(!$('updatesPanel').hidden)progressPanel.showModal()
   }
  }else if(tracking){
   const installed=x.Status?.startsWith('Installed ')||(ID&&x.Installed===ID)
   updateProgress(installed?'Update complete':'Update stopped',$('buildResult').textContent||'Check the installed version.',false)
  }
  updateBusy=x.Busy
  updateTarget=x.Commit||(x.Busy?ID:"")
  if(x.Busy)status.textContent='Update in progress'
  else if(x.Commit){
   const version=Name==='developer'?x.Commit.slice(0,10):x.Version
   status.textContent=x.Installed===x.Commit?'Up to date':version+(x.Ready?' · Ready to install':'')
  }
  else status.textContent='Check for updates to see the latest build.'
  if(!x.Ready)status.textContent+=' Run install.sh once to enable dashboard updates.'
  install.hidden=!x.Ready||x.Busy||!x.Commit||x.Installed===x.Commit
 }catch(e){
  status.textContent=e.message
  if(updateBusy)updateProgress('Reconnecting to BrokkrMedia','Waiting for the worker to respond…',true)
  else if(Op==='installUpdate')updateProgress('Could not confirm update',e.message,false)
 }finally{
  channel.disabled=$('checkBuild').disabled=updateBusy
  if(updateBusy&&(progressPanel.open||!$('updatesPanel').hidden))updateTimer=setTimeout(()=>updateBuild('updateStatus'),3000)
 }
}
$('updatesTab').addEventListener('click',()=>updateBuild('updateStatus'))
$('updateChannel').onchange=()=>{
 localStorage.setItem('brokkrChannel',$('updateChannel').value)
 updateTarget='';$('installBuild').hidden=true;channelInfo()
 updateBuild('updateStatus')
}
if(localStorage.getItem('brokkrChannel')==='developer')$('updateChannel').value='developer'
channelInfo()
$('checkBuild').onclick=()=>updateBuild('checkUpdate')
$('installBuild').onclick=async()=>{
 if(await confirmInDrawer('Install update',$('updateChannel').selectedOptions[0].text+' · '+updateTarget.slice(0,10),'BrokkrMedia will restart after active jobs finish. You may need to sign in again.'))updateBuild('installUpdate')
}
