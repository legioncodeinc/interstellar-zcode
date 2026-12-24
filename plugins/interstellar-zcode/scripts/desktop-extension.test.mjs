import test from 'node:test';
import assert from 'node:assert/strict';
import { tmpdir } from 'node:os';
import { realpathSync } from 'node:fs';
import { perform } from './desktop-extension.mjs';

const path=realpathSync(tmpdir());
const session={kind:'app',workspacePath:path,sessionId:'sess_local',project:{kind:'app',projectId:'local'}};
const base={path,sessionId:session.sessionId,action:'send',prompt:'hello',requestId:'request-0001'};

function fixture(){
 const sent=[];
 const api={
   async readSession(input){
     if(input.view==='messages')return {view:'messages',session,messages:[{role:'assistant',text:'READY'}]};
     return {view:'summary',summary:{session,availableActions:['sendToSession','openSession'],status:'idle'}};
   },
   async createSession(input){return {...await this.sendToSession(input),creation:'created',firstInput:'accepted'};},
   async sendToSession(input){
     sent.push(input);
     return {requestId:input.requestId,session,operation:{session,sessionId:session.sessionId,commandId:'op-1'},admission:'accepted',delivery:'start_now'};
   },
   async waitSessions({operations}){return {operations:[{operation:operations[0],status:'completed'}]};}
 };
 return {sent,api};
}
test('a signed request reaches one exact Desktop owner and wait never resends it',async()=>{
 const {api,sent}=fixture();
 const out=await perform(api,base);
 assert.deepEqual(sent,[{session,prompt:'hello',requestId:'request-0001'}]);
 assert.equal(out.commandId,'op-1');
 const done=await perform(api,{...base,action:'wait',commandId:'op-1',prompt:'READY'});
 assert.equal(done.state,'completed');
 await assert.rejects(perform(api,{...base,action:'wait',commandId:'op-1',prompt:'MISSING'}),{code:'mismatch'});
 assert.equal(sent.length,1);
});
test('open targets only a validated existing Desktop session and never starts a turn',async()=>{
 const {api,sent}=fixture();
 const opened=[];
 api.openSession=async input=>{opened.push(input);return {status:'opened',session};};
 const args={path,sessionId:session.sessionId,action:'open',requestId:base.requestId};
 assert.deepEqual(await perform(api,args),{state:'opened',sessionId:session.sessionId});
 await assert.rejects(perform(api,{...args,sessionId:'sess_other'}));
 await assert.rejects(perform(api,{...args,prompt:'unexpected'}));
 const original=api.readSession;
 for(const delta of [{archived:true},{availableActions:[]},{session:{...session,workspacePath:'/elsewhere'}}]){
   api.readSession=async input=>{const row=await original(input);Object.assign(row.summary,delta);return row;};
   await assert.rejects(perform(api,args));
 }
 assert.deepEqual(opened,[{session}]);
 assert.deepEqual(sent,[]);
});

test('creation binds to the exact registered project and model',async()=>{
 const {api,sent}=fixture();
 await perform(api,{...base,action:'create',anchorId:session.sessionId,model:'provider/model$low'});
 assert.deepEqual(sent,[{project:session.project,model:'provider/model$low',prompt:'hello',requestId:'request-0001'}]);
});
test('do not write to wrong, archived or busy tasks or retry an uncertain operation',async()=>{
 for (const delta of [{archived:true},{status:'running'},{availableActions:[]},{session:{...session,workspacePath:'/unrelated'}},{session:{...session,sessionId:'sess_other'}}]){
  const {api,sent}=fixture();
  const orig=api.readSession;
  api.readSession=async input=>{const r=await orig(input);Object.assign(r.summary,delta);return r;};
  await assert.rejects(perform(api,base));
  assert.equal(sent.length,0);
 }
 const {api,sent}=fixture();
 api.waitSessions=async()=>{throw new Error('disconnected')};
 await assert.rejects(perform(api,base));assert.equal(sent.length,1);
});

test('a missing Desktop owner is opened only on definite non-admission',async()=>{
 const {api,sent}=fixture();
 const original=api.sendToSession;
 let opens=0, calls=0, first;
 api.openSession=async({session:s})=>{assert.equal(s,session);opens++;return {status:'opened'};};
 api.sendToSession=async args=>{
   if(++calls===1){first=args;return {admission:'rejected',reason:'proto.sessionNotFound'};}
   assert.deepEqual(args,first);
   return original(args);
 };
 await perform(api,base);
 assert.equal(opens,1);
 assert.equal(sent.length,1);
 for (const failure of [{admission:'unknown',reason:'proto.sessionNotFound'},{admission:'rejected',reason:'guard.actionUnavailable'}]){
   calls=0;
   api.sendToSession=async()=>{calls++;return failure};
   await assert.rejects(perform(api,base));
   assert.equal(calls,1);assert.equal(opens,1);
 }
});

test('Desktop change proof is scoped to only the target and contains no content',async()=>{
 const {api}=fixture();const events=[];let stopped=0;
 api.onDidChangeList=cb=>{cb({kind:'delta',upserted:[{sessionId:'sess_wrong'}]});cb({kind:'delta',upserted:[{session}]});return{dispose(){stopped++}}};
 api.onDidChangeConversation=({sessionId},cb)=>{cb({sessionId,revision:1});cb({sessionId,revision:2});return{dispose(){stopped++}}};
 api.sendToSession=async()=>({admission:'rejected',reason:'private content'});
 await assert.rejects(perform(api,base,e=>events.push(e)));
 assert.deepEqual(events,['sidebar delta','conversation delta','rejection unspecified']);
 assert.equal(stopped,2);
});

test('ten consecutive handoffs release both listeners after every update',async()=>{
  let active=0, peak=0;
  const sub=()=>{active++;peak=Math.max(peak,active);return {dispose(){active--;}};};
  for(let n=0;n<10;n++){
    let index,conversation;
    const target={...session,sessionId:'sess_crew_'+n};
    const api={
      readSession:async()=>({view:'summary',summary:{session:target,status:'idle',availableActions:['sendToSession']}}),
      onDidChangeList(callback){index=callback;return sub();},
      onDidChangeConversation({sessionId},callback){conversation=callback;callback({sessionId,revision:0});return sub();},
      async sendToSession({requestId}){
        index({kind:'delta',upserted:[{session:target}]});
        conversation({sessionId:target.sessionId,revision:1});
        return {requestId,session:target,operation:{session:target,sessionId:target.sessionId,commandId:'command-'+n},admission:'accepted',delivery:'start_now'};
      },
      async waitSessions({operations}){return {operations:[{operation:operations[0],status:'completed'}]};}
    };
    await perform(api,{...base,sessionId:target.sessionId,requestId:'request-'+n});
    assert.equal(active,0);
  }
  assert.equal(peak,2);
});
