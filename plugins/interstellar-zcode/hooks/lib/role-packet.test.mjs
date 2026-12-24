import test from 'node:test';
import assert from 'node:assert/strict';
import { packetForEvent,rolePacket,sections } from './role-packet.mjs';
import {crewRoles} from '../../scripts/supervisor-client.mjs';
import {readFileSync} from 'node:fs';

test('every role uses its exact local command, agent, skill, guides and shared contract',()=>{
  const hooks=JSON.parse(readFileSync(new URL('../hooks.json',import.meta.url))).hooks;
  for(const event of ['SessionStart','UserPromptSubmit'])assert.equal(hooks[event][0].hooks.length,4);
  for(const role of crewRoles){
    const key=role.toLowerCase();
    const a=rolePacket(role,'role');
    assert.deepEqual(a.paths.slice(0,3),['commands/'+(role==='TARS'?'interstellar':key)+'.md','agents/crew-'+key+'.md','skills/crew-'+key+'/SKILL.md']);
    for(const section of ['role','guides','contract']){
      const pack=rolePacket(role,section);
      assert.ok(Buffer.byteLength(JSON.stringify(pack.text))<29000);
      for(const file of pack.paths)assert.ok(pack.text.includes(readFileSync(new URL('../../'+file,import.meta.url),'utf8')));
    }
  }
});
test('reject arbitrary role or section paths and refresh only for the enrolled task',()=>{
 assert.throws(()=>rolePacket('../x','role'));
 assert.throws(()=>rolePacket('COOP','../x'));
 const account={session:'sess_fixture',role:'COOP',key:'workspace'};
 const seen=new Set(); const cache={seen:k=>seen.has(k),mark:k=>seen.add(k)};
 const request=(event,prompt)=>packetForEvent(account,'role',event,prompt,cache);
 assert.ok(request('UserPromptSubmit','first'));
 assert.equal(request('UserPromptSubmit','more'),'');
 assert.ok(request('UserPromptSubmit','Interstellar instruction check'));
 assert.ok(request('SessionStart',''));
 assert.ok(packetForEvent({...account,session:'sess_other'},'role','UserPromptSubmit','first',cache));
 assert.equal(sections.length,4);
});

import { requestedSection } from './role-packet.mjs';
test('one as-needed section fits a cached registration without duplicating it',()=>{
 for(const name of sections){
   const prompt='Interstellar instruction check ['+name+'] proof';
   assert.deepEqual(sections.map(s=>requestedSection(prompt,s)).filter(Boolean),[name]);
 }
 assert.equal(requestedSection('Interstellar instruction check [../arbitrary] proof','role'),'role');
 assert.equal(requestedSection('unrelated','contract'),'contract');
});
