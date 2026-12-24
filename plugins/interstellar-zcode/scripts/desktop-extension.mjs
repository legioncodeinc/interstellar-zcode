// Local ZCode Extension Host adapter. Only the supervisor can originate
// requests. Never import application internals or read ZCode storage.
import { connect } from 'node:net';
import { createHmac, timingSafeEqual } from 'node:crypto';
import { lstatSync, readFileSync, realpathSync } from 'node:fs';
import { homedir } from 'node:os';
import { join, isAbsolute } from 'node:path';

const control = join(homedir(), 'Library/Application Support/Interstellar Supervisor/state/control');
const sessionId = /^sess_[a-zA-Z0-9_-]{1,128}$/;
const requestId = /^[a-zA-Z0-9_-]{8,160}$/;
const operations = new Map();
const reject = code => { throw Object.assign(new Error(code),{code}); };
function exact(ref, path, id) {
  if (ref?.kind !== 'app' || ref.workspacePath !== path || ref.sessionId !== id ||
      !sessionId.test(id) || ref.workspaceIdentity) reject('mismatch');
  return ref;
}

async function readTarget(api,path,id){
  if (!sessionId.test(id)) reject('mismatch');
  const r=await api.readSession({sessionId:id,view:'summary'});
  if(r.view!=='summary'||r.summary.archived)reject('missing');
  exact(r.summary.session,path,id);
  return r.summary;
}

async function projectFor(api,path,anchor){
  const row=await readTarget(api,path,anchor);
  if(row.session.project?.kind==='app')return row.session.project;
  let cursor;
  for(let n=0;n<5;n++){
    const page=await api.listSessions({limit:100,...(cursor?{cursor}:{})});
    const match=page.sessions.filter(x=>x.session.sessionId===anchor && x.session.workspacePath===path);
    if(match.length===1&&match[0].session.project?.kind==='app')return match[0].session.project;
    if(!page.nextCursor)break;
    cursor=page.nextCursor;
  }
  reject('missing');
}

function verifyOperation(op,path,id){
  if(!op?.commandId || op.commandId.length>256 || op.sessionId!==id)reject('mismatch');
  exact(op.session,path,id);
}

// Keep only non-content, per-task change signals while this operation runs.
// The extension never pushes, focuses or refreshes a chat on a read.
const observations = new Map();
function observe(api,id,log) {
  // ZCode caps simultaneous conversation subscriptions. Release each
  // observation as soon as its two update signals arrive. Leave headroom
  // for the host's own transient lookups on a busy crew.
  observations.get(id)?.();
  while(observations.size>=6) observations.values().next().value();
  const handles=[];
  let initial,changed=false,listed=false,timer,closed=false;
  const matches=row=>(row?.session?.sessionId??row?.sessionId??row?.ref?.sessionId)===id;
  const dispose=()=>{
    if(closed)return;
    closed=true;
    clearTimeout(timer);
    observations.delete(id);
    for (const h of handles) {
      try { h?.dispose?.(); } catch { /* a disconnected host already dropped its listeners */ }
    }
  };
  const complete=()=>{if(listed&&changed)queueMicrotask(dispose);};
  try {
    if(api.onDidChangeList)handles.push(api.onDidChangeList(e=>{
      if(!listed&&e.kind==='delta'&&e.upserted?.some(matches)){
        listed=true;log('sidebar delta');complete();
      }
    },()=>log('list subscription unavailable')));
    if(api.onDidChangeConversation)handles.push(api.onDidChangeConversation({sessionId:id},e=>{
      if(e.sessionId!==id)return;
      if(initial===undefined)initial=e.revision;
      else if(!changed&&initial!==e.revision){
        changed=true;log('conversation delta');complete();
      }
    },()=>{log('conversation subscription unavailable');queueMicrotask(dispose);}));
  } catch { dispose(); return ()=>{}; }
  if(!handles.length)return ()=>{};
  observations.set(id,dispose);
  timer=setTimeout(dispose,15000);
  timer.unref?.();
  return dispose;
}

function reasonCode(value){
  return typeof value==='string' && /^(?:proto|fault|guard|session|model|runtime|provider)\.[A-Za-z0-9._-]{1,90}$/.test(value) ? value : 'unspecified';
}

async function sendDesktop(api,row,key,prompt,log) {
  const args={session:row.session,requestId:key,prompt};
  const stop=observe(api,row.session.sessionId,log);
  let result;
  try {
    result=await api.sendToSession(args);
    if(result.admission==='rejected'){
      log('rejection '+reasonCode(result.reason));
      // A stale Desktop owner is different from a busy or ambiguous write.
      // Use the supported OpenSession action only on this explicit rejection.
      if(result.reason==='proto.sessionNotFound'&&row.availableActions.includes('openSession')&&api.openSession){
        const opened=await api.openSession({session:row.session});
        if(opened.status==='opened'){
          log('Desktop owner opened');
          await new Promise(resolve=>setTimeout(resolve,1200));
          const current=await readTarget(api,row.session.workspacePath,row.session.sessionId);
          if(current.status!=='idle'||!current.availableActions?.includes('sendToSession'))reject('busy');
          result=await api.sendToSession(args);
          if(result.admission==='rejected')log('rejection after open '+reasonCode(result.reason));
        }
      }
    }
    return result;
  } finally {
    if(result?.admission!=='accepted')stop();
  }
}

export async function perform(api,request,log=()=>{}) {
  const {action,path,anchorId,sessionId:id,requestId:key,prompt,commandId,model}=request;
  if (!requestId.test(key)||typeof path!=='string'||!isAbsolute(path)||realpathSync(path)!==path)reject('mismatch');
  if(action==='open'){
    if(prompt!==undefined||commandId!==undefined||anchorId!==undefined||model!==undefined)reject('invalid-input');
    const row=await readTarget(api,path,id);
    if(!row.availableActions?.includes('openSession')||!api.openSession)reject('forbidden');
    const result=await api.openSession({session:row.session});
    if(result.status!=='opened')reject('rejected');
    if(result.session)exact(result.session,path,id);
    return {sessionId:id,state:'opened'};
  }
  if(action==='inspect'){
    const row=await readTarget(api,path,id);
    return {sessionId:id,state:row.status};
  }
  if(action==='wait'){
    const op=operations.get(commandId);
    verifyOperation(op,path,id);
    const result=await api.waitSessions({operations:[op],mode:'all',timeoutMs:12000});
    const item=result.operations?.[0];
    verifyOperation(item?.operation,path,id);
    if(item.operation.commandId!==commandId)reject('mismatch');
    if(item.status==='completed'){
      const rows=await api.readSession({session:op.session,view:'messages',limit:100});
      exact(rows.session,path,id);
      if(rows.view!=='messages' || !rows.messages.some(row=>row.role==='assistant'&&row.text.trim()===prompt))reject('mismatch');
    }
    return {sessionId:id,commandId,state:item.status};
  }
  if(action!=='create'&&action!=='send')reject('unsupported');
  if(typeof prompt!=='string'||prompt.trim()===''||[...prompt].length>4000)reject('invalid-input');
  let result;
  if(action==='create'){
    const project=await projectFor(api,path,anchorId);
    if(typeof model!=='string'||!model.length||model.length>700)reject('invalid-input');
    result=await api.createSession({project,prompt,model,requestId:key});
    if(result.creation!=='created'||result.firstInput!=='accepted')reject(result.creation==='rejected'?'rejected':'unknown');
  }else{
    const row=await readTarget(api,path,id);
    if(row.status!=='idle')reject('busy');
    if(!row.availableActions?.includes('sendToSession'))reject('forbidden');
    result=await sendDesktop(api,row,key,prompt,log);
    if(result.admission!=='accepted')reject(result.admission==='rejected'?'rejected':'unknown');
  }
  if(result.requestId!==key)reject('mismatch');
  const target=action==='create'?result.session?.sessionId:id;
  exact(result.session,path,target);
  verifyOperation(result.operation,path,target);
  if(operations.size>=256)operations.delete(operations.keys().next().value);
  operations.set(result.operation.commandId,result.operation);
  // Query the accepted operation, never resubmit the turn.
  const probe=await api.waitSessions({operations:[result.operation],mode:'all',timeoutMs:0});
  const status=probe.operations?.[0];
  verifyOperation(status?.operation,path,target);
  if(status.operation.commandId!==result.operation.commandId||!['accepted','queued','running','completed','needs_attention'].includes(status.status))reject('unknown');
  return {sessionId:target,commandId:result.operation.commandId,state:result.delivery};
}

function proof(key,side,challenge){
  return createHmac('sha256',key).update('interstellar.desktop.v1/'+side+'/'+challenge).digest('hex');
}

let stopped=true, socket, timer;
export function activate(ctx){
  if(process.platform!=="darwin"||!stopped)return;
  stopped=false;
  const again=()=>{if(!stopped)timer=setTimeout(attach,2000);};
  function attach(){
    if(stopped)return;
    const name=join(control,'ui.sock'),file=join(control,'desktop.json');
    try{
      if(realpathSync(control)!==control)reject('mismatch');
      for(const item of [control,name,file]){
        const info=lstatSync(item);
        if(info.uid!==process.getuid()||(info.mode&0o077)!==0||
           !(item===file?info.isFile()&&info.size<128:item===name?info.isSocket():info.isDirectory()))reject('mismatch');
      }
    }catch{again();return;}
    const client=connect(name);
    socket=client;
    ctx.log.info("Interstellar Supervisor connecting to local service");
    let ready=false, line='',busy=false;
    client.setEncoding('utf8');
    client.on('error',()=>client.destroy());
    client.once('close',()=>{if(client===socket)again();});
    client.on('data',async data=>{
      line+=data;
      if(line.length>65536||busy){client.destroy();return;}
      if(!line.includes('\n'))return;
      busy=true;
      let req;
      try{
        req=JSON.parse(line);line='';
        if(!ready){
          const key=Buffer.from(JSON.parse(readFileSync(file,'utf8')),'hex');
          if(key.length!==32||!/^[a-f0-9]{48}$/.test(req.challenge)||
             !timingSafeEqual(Buffer.from(req.proof),Buffer.from(proof(key,'server',req.challenge))))reject('mismatch');
          client.write(JSON.stringify({proof:proof(key,'extension',req.challenge)})+'\n');
          key.fill(0);ready=true;
          ctx.log.info("Interstellar Supervisor channel ready");
          return;
        }
        const result=await perform(ctx.sessions,req,event=>ctx.log.info('Interstellar Desktop event',event));
        ctx.log.info("Interstellar Desktop action",req.action,result.state);
        client.write(JSON.stringify({requestId:req.requestId,code:'ok',...result})+'\n');
      }catch(error){
        if(!ready){client.destroy();return;}
        const code=typeof error?.code==='string'&&/^[a-z_-]{1,48}$/.test(error.code)?error.code:'failed';
        client.write(JSON.stringify({requestId:req?.requestId,code})+'\n');
        ctx.log.warn('Interstellar Desktop request stopped',code);
      }finally{busy=false;}
    });
  }
  attach();
}
export function deactivate(){
  stopped=true;clearTimeout(timer);socket?.destroy();operations.clear();
  for(const stop of [...observations.values()]) stop();
}
