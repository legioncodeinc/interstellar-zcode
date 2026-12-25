import test from "node:test";
import assert from "node:assert/strict";
import {mkdtempSync, chmodSync, realpathSync, mkdirSync, readFileSync, writeFileSync, rmSync, existsSync} from "node:fs";
import {spawnSync} from "node:child_process";
import {join,dirname} from "node:path";
import {tmpdir} from "node:os";
import {fileURLToPath} from "node:url";
import {enrollment, verifyEnrollment, enrollmentMarker} from "./supervisor-mode.mjs";
import {publicMode} from "./supervisor-client.mjs";

function fixture(t) {
  const home=realpathSync(mkdtempSync(join(tmpdir(),"interstellar-mode-")));
  t.after(()=>rmSync(home,{recursive:true,force:true}));
  const session="sess_example", role="TARS", key="ws1_0123456789abcdef0123";
  const state=join(home,"Library/Application Support/Interstellar Supervisor/state");
  const project=join(state,"projects",key);
  const cwd=join(home,"workspace");
  const env={HOME:home, INTERSTELLAR_HOME:join(home,".interstellar"), PATH:process.env.PATH, ZCODE_SESSION_ID:session,ZCODE_PROJECT_DIR:cwd};
  const claim={sessionId:session,role,state:"owned",claimGeneration:2,connectionGeneration:3};
  const binding={workspaceKey:key,workspace:{workspacePath:cwd},enabled:true,interactiveCompatible:true,connectionGeneration:3};
  const roster={workspaceKey:key,claims:[claim]};
  const live={...roster,connectionGeneration:3,interactive:true,desktopConnected:true};
  const put=(name,data)=>writeFileSync(join(project,name),JSON.stringify(data),{mode:0o600});
  const lookup=()=>enrollment(session,cwd,env,state,"darwin");
  mkdirSync(cwd);
  function enroll(){
    mkdirSync(join(project,"crew"),{recursive:true});
    put("binding.json",binding);
    put("roster.json",roster);
    put("crew/TARS.json",{session,role,generation:2,principal:"prin_example"});
  }
  return {home,session,role,key,state,project,cwd,env,claim,binding,roster,live,put,lookup,enroll};
}

test("ordinary sessions stay plugin-only without an MCP call, including other tasks in a crew workspace",t=>{
  const f=fixture(t);
  let probes=0;
  const read=()=>{probes++;return f.live;};
  assert.equal(verifyEnrollment(f.lookup(),read).mode,"plugin-only");
  f.enroll();
  for(const platform of ["linux","win32"]){
    assert.equal(verifyEnrollment(enrollment(f.session,f.cwd,f.env,f.state,platform),read).reason,"unsupported-platform");
  }
  const env={...f.env,ZCODE_SESSION_ID:"sess_neighbor"};
  const other=enrollment(env.ZCODE_SESSION_ID,f.cwd,env,f.state,"darwin");
  assert.equal(verifyEnrollment(other,read).reason,"other-task-in-crew-workspace");
  f.put("roster.json",{...f.roster,claims:null});
  const empty=enrollment(env.ZCODE_SESSION_ID,f.cwd,env,f.state,"darwin");
  assert.equal(verifyEnrollment(empty,read).reason,"not-enrolled");
  assert.equal(probes,0);
});

test("a local match requires current signed ownership and a live Desktop channel",t=>{
  const f=fixture(t); f.enroll();
  const local=f.lookup();
  assert.deepEqual(publicMode(verifyEnrollment(local,()=>f.live)),{mode:"supervised",role:"TARS",reason:"connected"});
  for (const reply of [
    null, f.roster, {...f.live,desktopConnected:false}, {...f.live,interactive:false},
    {...f.live,connectionGeneration:4}, {...f.live,workspaceKey:"other"},
    {...f.live,claims:[]}, {...f.live,claims:[f.claim,f.claim]},
    ...[{role:"CASE"},{sessionId:"sess_wrong"},{claimGeneration:3},{state:"released"},{connectionGeneration:4}]
      .map(delta=>({...f.live,claims:[{...f.claim,...delta}]}))
  ]) assert.equal(verifyEnrollment(local,()=>reply).mode,"disconnected");
  const failed=verifyEnrollment(local,()=>{throw new Error("private");});
  assert.deepEqual(publicMode(failed),{mode:"disconnected",reason:"supervisor-unavailable"});
  assert.equal(verifyEnrollment(f.lookup(),()=>f.live).mode,"supervised");
});

test("partial enrollment, stale records, mismatches and missing previously claimed state never become ordinary", t=>{
  const f=fixture(t); f.enroll();
  const disconnected=()=>assert.equal(f.lookup().mode,"disconnected");
  f.put("binding.json",{...f.binding,enabled:false});disconnected();
  f.put("binding.json",f.binding);
  f.put("roster.json",{...f.roster,claims:[]});disconnected();
  f.put("roster.json",{...f.roster,claims:[{...f.claim,state:"ambiguous"}]});disconnected();
  f.put("roster.json",f.roster);
  assert.equal(enrollment(f.session,f.home,f.env,f.state,"darwin").mode,"disconnected");
  assert.equal(enrollment(f.session,f.cwd,{...f.env,ZCODE_SESSION_ID:"sess_wrong"},f.state,"darwin").mode,"disconnected");
  chmodSync(join(f.project,"roster.json"),0o666);disconnected();
  rmSync(f.project,{recursive:true});
  const markers=join(f.home,".interstellar/interstellar-zcode/loaded-roles");
  mkdirSync(markers,{recursive:true});
  writeFileSync(join(markers,enrollmentMarker(f.session)),"1\n");
  disconnected();
});

// Run the real hook and CLI in a temporary home. The synthetic MCP process
// responds only to roster reads and records method names, never prompt text.
test("the installed hook shape rechecks connectivity, blocks fallback, and recovers without restarting", {skip:process.platform!=="darwin"},t=>{
  const f=fixture(t);
  const client=fileURLToPath(new URL("./supervisor-client.mjs",import.meta.url));
  const hook=fileURLToPath(new URL("../hooks/crew-hook.mjs",import.meta.url));
  const executable=join(f.home,"Applications/Interstellar Supervisor.app/Contents/MacOS/interstellar-supervisor");
  const run=(file,args,input)=>spawnSync(process.execPath,[file,...args],{cwd:f.cwd,env:f.env,input,encoding:"utf8",timeout:5500});
  const prompt=(text,section="role")=>{
    const r=run(hook,["UserPromptSubmit","--section",section],JSON.stringify({session_id:f.session,cwd:f.cwd,prompt:text}));
    assert.equal(r.status,0,r.stderr);
    return JSON.parse(r.stdout).hookSpecificOutput?.additionalContext || "";
  };
  assert.equal(prompt("normal question"),"");
  assert.match(prompt("/case"),/plugin-only/);
  const doctor=fileURLToPath(new URL("./doctor.mjs",import.meta.url));
  const diagnostic=()=>JSON.parse(run(doctor,["check","--json","--repo",f.cwd],"").stdout).checks.find(c=>c.id==="supervisor-mode");
  assert.match(diagnostic().message,/plugin-only/);
  f.enroll();
  assert.match(prompt("/coop"),/disconnected/);
  assert.equal(diagnostic().status,"WARN");
  const local=join(f.home,".interstellar/interstellar-zcode/sessions",f.session+".json");
  assert.equal(JSON.parse(readFileSync(local)).role,"case");
  mkdirSync(dirname(executable),{recursive:true});
  writeFileSync(executable,[
    "#!/usr/bin/env node",
    "const fs=require('node:fs');",
    "const call=JSON.parse(fs.readFileSync(0,'utf8').trim().split('\\n').pop());",
    "fs.appendFileSync('called',call.params.name+'\\n');",
    "if(call.params.name!=='role_list')process.exit(1);",
    "console.log(JSON.stringify({id:1,result:{serverInfo:{name:'interstellar-supervisor'}}}));",
    "console.log(JSON.stringify({id:2,result:{structuredContent:JSON.parse(fs.readFileSync('live','utf8'))}}));"
  ].join("\n"),{mode:0o700});
  const setLive=value=>writeFileSync(join(f.cwd,"live"),JSON.stringify(value));
  setLive(f.live);
  assert.match(prompt("check"),/mode: supervised/);
  assert.match(prompt("check","contract"),/CONTRACT_STAMP/);
  assert.equal(readFileSync(join(f.cwd,"called"),"utf8"),"role_list\n");
  setLive({...f.live,desktopConnected:false});
  assert.match(prompt("/coop"),/desktop-offline/);
  const route=run(client,["route"],"{}");
  assert.equal(route.status,1);
  assert.equal(readFileSync(join(f.cwd,"called"),"utf8"),"role_list\n".repeat(3));
  setLive(f.live);
  assert.match(prompt("recover"),/mode: supervised/);
  const mode=run(client,["mode"],"");
  assert.deepEqual(JSON.parse(mode.stdout),{mode:"supervised",role:"TARS",reason:"connected"});
  const current=diagnostic();
  assert.equal(current.status,"PASS");
  assert.match(current.message,/supervised/);
  assert.ok(!JSON.stringify(current).includes(f.session));
  assert.ok(!JSON.stringify(current).includes(f.key));
  assert.ok(existsSync(join(f.home,".interstellar/interstellar-zcode/loaded-roles",enrollmentMarker(f.session))));
  rmSync(f.project,{recursive:true});
  assert.match(prompt("/coop"),/enrollment-missing/);
});

test("explicit removal overrides a remembered role only in the verified workspace", t=>{
  const f=fixture(t);
  f.enroll();
  const dir=join(f.home,".interstellar/interstellar-zcode/loaded-roles");
  mkdirSync(dir,{recursive:true});
  writeFileSync(join(dir,enrollmentMarker(f.session)),"1\n");
  const off={...f.binding,enabled:false,unmanagedAt:new Date().toISOString()};
  f.put("binding.json",off);
  let calls=0;
  const probe=()=>verifyEnrollment(f.lookup(),()=>{calls++;return f.live;});
  assert.deepEqual(probe(),{mode:"plugin-only",reason:"workspace-unmanaged"});
  assert.equal(enrollment(f.session,f.home,f.env,f.state,"darwin").mode,"disconnected");
  for(const delta of [{enabled:true},{unmanagedAt:undefined},{unmanagedAt:"bad"},{interactiveCompatible:false}]){
    f.put("binding.json",{...off,...delta});
    assert.equal(probe().mode,"disconnected");
  }
  assert.equal(calls,0);
  f.put("binding.json",f.binding);
  assert.equal(probe().mode,"supervised");
  assert.equal(calls,1);
});
