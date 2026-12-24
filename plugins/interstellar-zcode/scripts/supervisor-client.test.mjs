import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, realpathSync, mkdirSync, writeFileSync, rmSync} from 'node:fs';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {memberFor} from './supervisor-client.mjs';

test('only an owned session in its original verified project selects a member', t => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'interstellar-member-')));
  t.after(() => rmSync(root, {recursive:true}));
  const key = 'ws1_0123456789abcdef0123';
  const dir = join(root,'projects',key);
  mkdirSync(join(dir,'crew'),{recursive:true});
  const put = (name,obj) => writeFileSync(join(dir,name),JSON.stringify(obj),{mode:0o600});
  const session = 'sess_fixture';
  const env = {ZCODE_SESSION_ID:session,ZCODE_PROJECT_DIR:root};
  const binding = {enabled:true,interactiveCompatible:true,workspaceKey:key,workspace:{workspacePath:root},connectionGeneration:2};
  const claim = {role:'COOP',sessionId:session,state:'owned',claimGeneration:4,connectionGeneration:2};
  put('binding.json',binding);
  put('crew/COOP.json',{session,role:'COOP',principal:'prin_fixture',generation:4});
  const read = () => memberFor(session,root,env,root,'darwin');
  assert.equal(read(),null);
  put('roster.json',{workspaceKey:key,claims:[claim]});
  assert.deepEqual(read(),{key,role:'COOP',session});
  assert.equal(memberFor('sess_other',root,env,root,'darwin'),null);
  assert.equal(memberFor(session,dir,env,root,'darwin'),null);
  for (const delta of [{state:'starting'},{state:'ambiguous'},{sessionId:'sess_other'},{connectionGeneration:3},{claimGeneration:5}]) {
    put('roster.json',{workspaceKey:key,claims:[{...claim,...delta}]});
    assert.equal(read(),null);
  }
  put('roster.json',{workspaceKey:key,claims:[claim,claim]});
  assert.equal(read(),null);
  put('roster.json',{workspaceKey:key,claims:[claim]});
  put('binding.json',{...binding,enabled:false});
  assert.equal(read(),null);
});

import { crewRoles } from './supervisor-client.mjs';
import { ROLES } from '../hooks/crew-hook.mjs';

test('the signed client covers every installed role and no other names',()=>{
  assert.deepEqual([...crewRoles].sort(),Object.keys(ROLES).map(s=>s.toUpperCase()).sort());
  assert.equal(new Set(crewRoles).size,10);
});
