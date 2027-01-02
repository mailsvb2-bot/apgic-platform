import assert from "node:assert/strict";
import test from "node:test";
import {
 readConsultationReadiness, confirmConsultationReadiness,
 readProviderConsultationResult, recordClientOutcome, readClientOutcome, requestConsultationJoin,
} from "./consultation-journey-client.ts";

const id = "00000000-0000-4000-8000-000000000001";
const cfg = {baseURL:"https://apgic.ru", sessionCookie:"__Host-apgic_session=test"};
const ready = {booking_id:id,role:"CLIENT",booking_state:"CONFIRMED",
  opens_at:"2026-10-12T10:00:00Z",closes_at:"2026-10-12T11:00:00Z"};
test("native readiness uses authenticated canonical API; never synthesizes presence",async()=>{
  let post=false;
  const t=async (_:string,init:{method:string;headers:Record<string,string>})=>{
    assert.equal(init.headers.Cookie,cfg.sessionCookie);
    if(init.method==="POST"){post=true;assert.equal(init.headers["X-APGIC-Request"],"consultation-v1");}
    return {status:200,async json(){return ready;}};
  };
  assert.equal((await readConsultationReadiness(cfg,id,t)).role,"CLIENT");
  assert.equal((await confirmConsultationReadiness(cfg,id,t)).booking_id,id);
  assert.equal(post,true);
  await assert.rejects(readConsultationReadiness({...cfg,baseURL:"http://foreign.test"},id,t),/CONSULT_ORIGIN_INVALID/);
});
test("native result requires signed-provider completion projection, not just status",async()=>{
  const t=(data:unknown,status=200)=>async()=>({status,async json(){return data;}});
  await assert.rejects(readProviderConsultationResult(cfg,id,t({booking_id:id,state:"COMPLETED",provider_instance_id:"comm-1"})),/CONSULT_RESULT_INVALID/);
  const result=await readProviderConsultationResult(cfg,id,t({booking_id:id,state:"COMPLETED",
    provider_instance_id:"comm-1",completion_evidence_ref:"evidence/provider-1"}));
  assert.equal(result.state,"COMPLETED");
  await assert.rejects(readProviderConsultationResult(cfg,id,t({},403)),/CONSULT_SESSION_REQUIRED/);
});
test("native client outcome cannot be created with malformed values or wrong booking",async()=>{
  const t=async (_:string,init:{headers:Record<string,string>;body?:string})=>{
    assert.equal(init.headers["X-APGIC-Request"],"consultation-v1");
    assert.match(init.body??"", /match_satisfaction/);
    return {status:200,async json(){return {booking_id:id,progress:1,match_satisfaction:5,reported_at:"2026-10-12T11:10:00Z",idempotent:false};}};
  };
  assert.equal((await recordClientOutcome(cfg,id,1,5,"client-feedback-retry-001",t)).progress,1);
  await assert.rejects(recordClientOutcome(cfg,id,20,5,"client-feedback-retry-001",t),/CONSULT_OUTCOME_INVALID/);
  await assert.rejects(recordClientOutcome(cfg,id,1,5,"too-short",t),/CONSULT_OUTCOME_INVALID/);
});

test("native room authorization uses one booked resource and rejects unsafe server grants", async () => {
  let issuerCalls = 0;
  const roomRequest = async (url: string, init: {
    method: string; headers: Record<string,string>;
  }) => {
    issuerCalls++;
    assert.equal(url, "https://apgic.ru/v1/consultations/" + id + "/join");
    assert.equal(init.headers["X-APGIC-Request"], "consultation-v1");
    assert.equal(init.headers["Idempotency-Key"], "join-credential-key-00001");
    assert.equal(init.headers.Cookie, cfg.sessionCookie);
    return { status: 200, async json() {
      return {
        booking_id: id, provider_instance_id: "provider-1",
        join_uri: "https://media.example/session?id=opaque", credential_scope: "ROOM_JOIN",
        credential_expires_at: "2030-10-12T12:00:00Z", reason_code: "COMM_JOIN_ALLOWED",
      };
    } };
  };
  const grant = await requestConsultationJoin(cfg,id,"join-credential-key-00001",roomRequest);
  assert.equal(grant.credential_scope, "ROOM_JOIN");
  assert.equal(issuerCalls,1);
  await assert.rejects(
    requestConsultationJoin(cfg,id,"invalid key with spaces",roomRequest),/COMM_JOIN_KEY_INVALID/
  );
  assert.equal(issuerCalls,1);
  await assert.rejects(requestConsultationJoin(cfg,id,"join-credential-key-00001",
    async()=>({status:200,async json(){return {...grant,join_uri:"https://media.example@evil.example/"};}})),
    /COMM_JOIN_GRANT_INVALID/);
  await assert.rejects(requestConsultationJoin(cfg,id,"join-credential-key-00001",
    async()=>({status:503,async json(){return {};}})),/CONSULT_UNAVAILABLE/);
});

test("native personal booking handoff rejects stale screen, revoked participant and expired credential", async()=>{
  const {openNativeConsultationRoom}=await import('./consultation-journey-client.ts');
  const {createConsultationViewAuthority}=await import('../../../packages/contracts/src/consultation-access.ts');
  const both={...ready,client_ready_at:ready.opens_at,specialist_ready_at:ready.opens_at};
  const grant={booking_id:id,provider_instance_id:"provider-1",join_uri:"https://media.example/room?token=synthetic",credential_scope:"ROOM_JOIN",credential_expires_at:"2030-10-12T12:00:00Z",reason_code:"COMM_JOIN_ALLOWED"};
  let opened=0,issued=0;
  const open=async(url:string)=>{assert.equal(url,grant.join_uri);opened++;};
  const issuedCallback=()=>{issued++;};
  const transport=(snapshot:unknown=both,code=200,credential=grant)=>async(url:string)=>({status:url.endsWith('/join')?200:code,async json(){return url.endsWith('/join')?credential:snapshot;}});
  const policy=createConsultationViewAuthority();
  const key="native-test-idempotency-0001";
  assert.equal((await openNativeConsultationRoom(cfg,id,"CLIENT",key,policy.capture(),open,issuedCallback,transport()))?.booking_id,id);
  assert.equal(opened,1);assert.equal(issued,1);
  const old=policy.capture();policy.invalidate();
  assert.equal(await openNativeConsultationRoom(cfg,id,"CLIENT",key,old,open,issuedCallback,transport()),null);
  const late=policy.capture();
  assert.equal(await openNativeConsultationRoom(cfg,id,"CLIENT",key,late,open,issuedCallback,async(url)=>{
    const response=await transport()(url);if(url.endsWith('/join'))policy.invalidate();return response;
  }),null);
  await assert.rejects(openNativeConsultationRoom(cfg,id,"CLIENT",key,policy.capture(),open,issuedCallback,transport({...both,consultation_state:"COMPLETED"})),/CONSULT_ACCESS_CHANGED/);
  await assert.rejects(openNativeConsultationRoom(cfg,id,"CLIENT",key,policy.capture(),open,issuedCallback,transport({...both,role:"SPECIALIST"})),/CONSULT_ACCESS_CHANGED/);
  await assert.rejects(openNativeConsultationRoom(cfg,id,"CLIENT",key,policy.capture(),open,issuedCallback,transport({},403)),/CONSULT_SESSION_REQUIRED/);
  await assert.rejects(openNativeConsultationRoom(cfg,id,"CLIENT",key,policy.capture(),open,issuedCallback,transport(both,200,{...grant,credential_expires_at:"2020-01-01T00:00:00Z"})),/COMM_JOIN_GRANT_INVALID/);
  assert.equal(opened,1);
});

test("same pending outcome replays across ambiguous response and reload; explicit later report gets a new anchor",async()=>{
 const {prepareConsultationOutcome,submitVerifiedConsultationOutcome,createConsultationViewAuthority}=await import('../../../packages/contracts/src/consultation-access.ts');
 const authority=createConsultationViewAuthority();
 const completedReady={...ready,role:"CLIENT",booking_state:"COMPLETED",consultation_state:"COMPLETED"} as const;
 const result={booking_id:id,state:"COMPLETED",provider_instance_id:"provider",completion_evidence_ref:"signed-complete"} as const;
 const draft=prepareConsultationOutcome(id,1,4,null);
 assert.equal(draft.idempotency_key,prepareConsultationOutcome(id,1,4,null).idempotency_key);
 let committed: {booking_id:string;progress:number;match_satisfaction:number;reported_at:string;idempotent:boolean}|null=null,writes=0;
 const post=async(d:typeof draft)=>{writes++;assert.deepEqual(d,draft);if(!committed){committed={booking_id:id,progress:d.progress,match_satisfaction:d.match_satisfaction,reported_at:"2026-10-12T11:20:00Z",idempotent:false};throw Error("reply lost");}return {...committed,idempotent:true};};
 await assert.rejects(submitVerifiedConsultationOutcome(id,draft,authority.capture(),async()=>completedReady,async()=>result,post),/reply lost/);
 const reread=await readClientOutcome(cfg,id,async(url,init)=>{assert.match(url,/\/outcome$/);assert.equal(init.method,"GET");assert.equal(init.headers.Cookie,cfg.sessionCookie);return {status:200,async json(){return committed;}};});
 assert.ok(reread);assert.equal(reread.progress,1);
 const saved=await submitVerifiedConsultationOutcome(id,draft,authority.capture(),async()=>completedReady,async()=>result,post);
 assert.equal(saved?.idempotent,true);assert.equal(writes,2);
 assert.notEqual(prepareConsultationOutcome(id,1,4,saved).idempotency_key,draft.idempotency_key);
 await assert.rejects(submitVerifiedConsultationOutcome(id,draft,authority.capture(),async()=>({...completedReady,role:"SPECIALIST"}),async()=>result,post),/CONSULT_ACCESS_CHANGED/);
 await assert.rejects(submitVerifiedConsultationOutcome(id,draft,authority.capture(),async()=>completedReady,async()=>({...result,completion_evidence_ref:""}),post),/CONSULT_RESULT_INVALID/);
 const stale=authority.capture();authority.invalidate();assert.equal(await submitVerifiedConsultationOutcome(id,draft,stale,async()=>completedReady,async()=>result,post),null);
 const late=authority.capture();assert.equal(await submitVerifiedConsultationOutcome(id,draft,late,async()=>{authority.invalidate();return completedReady;},async()=>result,post),null);
 assert.equal(writes,2);
});

test("native outcome read and submission reject malformed or other identity data and unavailable API",async()=>{
 const valid={booking_id:id,progress:0,match_satisfaction:3,reported_at:"2026-10-12T11:20:00Z",idempotent:false};
 assert.equal(await readClientOutcome(cfg,id,async()=>({status:404,async json(){throw Error("hidden");}})),null);
 for(const body of [{...valid,progress:5},{...valid,progress:0.5},{...valid,match_satisfaction:0},{...valid,reported_at:'invalid'},{...valid,booking_id:'other'},{...valid,idempotent:undefined}]){
   await assert.rejects(readClientOutcome(cfg,id,async()=>({status:200,async json(){return body;}})),/CONSULT_OUTCOME_INVALID/);
 }
 await assert.rejects(readClientOutcome(cfg,id,async()=>({status:403,async json(){return {};}})),/CONSULT_SESSION_REQUIRED/);
 await assert.rejects(recordClientOutcome(cfg,id,1,4,"feedback-retry-0001",async()=>({status:200,async json(){return valid;}})),/CONSULT_OUTCOME_INVALID/);
});

test("only explicit room authority rejection retires the pending request key",async()=>{
 const {consultationJoinMustRenewKey}=await import('../../../packages/contracts/src/consultation-access.ts');
 const key="native-authority-retry-001";
 for(const [status,body,renew] of [
   [403,{code:"COMM_JOIN_AUTHORITY_CHANGED"},true],
   [503,{code:"COMM_JOIN_AUTHORITY_CHANGED"},false],
   [403,{code:"COMM_JOIN_PROVIDER_ROUTE_MISMATCH"},false],
   [403,{},false],[409,{code:"COMM_JOIN_NOT_COMMITTED"},false],
 ] as const){
   await assert.rejects(requestConsultationJoin(cfg,id,key,async(_,init)=>{
     assert.equal(init.headers["Idempotency-Key"],key);
     return {status,async json(){return body;}};
   }),error=>{assert.equal(consultationJoinMustRenewKey(error),renew);return true;});
 }
 await assert.rejects(requestConsultationJoin(cfg,id,key,async()=>{throw Error("response lost");}),error=>{
   assert.equal(consultationJoinMustRenewKey(error),false);return true;
 });
});

test("selected specialist appointment binds subsequent readiness and join to exact signed identity",async()=>{
 const expectedIdentity="11111111-1111-4111-8111-111111111111";
 const scoped={...cfg,expectedIdentity};
 let reads=0;
 const both={...ready,role:"SPECIALIST",client_ready_at:"2026-10-12T11:00:00Z",specialist_ready_at:"2026-10-12T11:00:00Z"} as const;
 await readConsultationReadiness(scoped,id,async(_url,init)=>{
  assert.equal(init.headers["X-Consultation-Participant-Identity"],expectedIdentity);reads++;
  return {status:200,async json(){return both;}};
 });
 await assert.rejects(requestConsultationJoin(scoped,id,"owned-specialist-join-0001",async(_url,init)=>{
  assert.equal(init.headers["X-Consultation-Participant-Identity"],expectedIdentity);reads++;
  return {status:403,async json(){return {code:"CONSULT_PARTICIPANT_CHANGED"};}};
 }),/CONSULT_SESSION_REQUIRED/);
 assert.equal(reads,2);
 await assert.rejects(readConsultationReadiness({...cfg,expectedIdentity:"not-a-uuid"},id,async()=>{throw Error("transport must not run");}),/CONSULT_PARTICIPANT_INVALID/);
});

test("ordinary committed readiness with lost ACK recovers exact server receipt once",async()=>{
  const {confirmConsultationReadinessWithReadback,consultationReadinessMessage}=await import('../../../packages/contracts/src/consultation-access.ts');
  for(const role of ['CLIENT','SPECIALIST'] as const){
    const calls:string[]=[];
    const value={...ready,role,client_ready_at:ready.opens_at,specialist_ready_at:ready.opens_at};
    const transport=async (_:string,init:{method:string})=>{
      calls.push(init.method);
      if(init.method==='POST')throw new TypeError('ordinary lost acknowledgement');
      return {status:200,async json(){return value;}};
    };
    const saved=await confirmConsultationReadinessWithReadback(id,role,()=>true,
      ()=>confirmConsultationReadiness(cfg,id,transport),()=>readConsultationReadiness(cfg,id,transport));
    assert.deepEqual(calls,['POST','GET']);
    assert.ok(saved);assert.equal(saved.role,role);assert.match(consultationReadinessMessage(saved),/обеих сторон/);
  }
});
test("private outcome stalled read, precondition and committed write expire; only explicit same-key retry writes",async t=>{
 const {prepareConsultationOutcome,submitVerifiedConsultationOutcome,createConsultationViewAuthority}=await import('../../../packages/contracts/src/consultation-access.ts');
 t.mock.timers.enable({apis:["setTimeout"]});
 const completedReady={...ready,role:"CLIENT",booking_state:"COMPLETED",consultation_state:"COMPLETED"} as const;
 const result={booking_id:id,state:"COMPLETED",provider_instance_id:"provider",completion_evidence_ref:"signed-complete"} as const;
 const authority=createConsultationViewAuthority(),draft=prepareConsultationOutcome(id,1,4,null);
 let captured:AbortSignal|undefined;
 for(const stallBody of [false,true]){
  const old=readClientOutcome(cfg,id,async(_,init)=>{
   captured=init.signal;
   if(stallBody)return {status:200,json:()=>new Promise(()=>{})};
   return new Promise(()=>{});
  });
  const denied=assert.rejects(old,/CONSULT_EVIDENCE_TIMEOUT/);
  await Promise.resolve();t.mock.timers.tick(8000);await denied;assert.equal(captured?.aborted,true);
 }
 assert.equal(await readClientOutcome(cfg,id,async()=>({status:404,json:async()=>null})),null);
 let writes=0,preconditionSignal:AbortSignal|undefined;
 const unavailable=submitVerifiedConsultationOutcome(id,draft,authority.capture(),signal=>{preconditionSignal=signal;return new Promise(()=>{});},async()=>result,async()=>{writes++;throw Error("unexpected");});
 const denied=assert.rejects(unavailable,/CONSULT_EVIDENCE_TIMEOUT/);
 t.mock.timers.tick(8000);await denied;assert.equal(preconditionSignal?.aborted,true);assert.equal(writes,0);
 const committed={booking_id:id,progress:1,match_satisfaction:4,reported_at:"2026-10-12T11:10:00Z",idempotent:false};
 let begin!:()=>void;const started=new Promise<void>(r=>{begin=r;});
 const original=submitVerifiedConsultationOutcome(id,draft,authority.capture(),async()=>completedReady,async()=>result,async(value,signal)=>{writes++;assert.deepEqual(value,draft);captured=signal;begin();return new Promise(()=>{});});
 const rejected=assert.rejects(original,/CONSULT_EVIDENCE_TIMEOUT/);
 await started;t.mock.timers.tick(8000);await rejected;assert.equal(captured?.aborted,true);assert.equal(writes,1);
 const read=await readClientOutcome(cfg,id,async()=>({status:200,json:async()=>committed}));assert.equal(read?.progress,1);
 const recorded=await submitVerifiedConsultationOutcome(id,draft,authority.capture(),async()=>completedReady,async()=>result,async(value)=>{writes++;assert.deepEqual(value,draft);return {...committed,idempotent:true};});
 assert.equal(recorded?.idempotent,true);assert.equal(writes,2);
});

test("canonical native readiness and result reads bound both response headers and body and permit a fresh explicit read",async t=>{
 t.mock.timers.enable({apis:["setTimeout"]});
 const completed={booking_id:id,state:"COMPLETED",provider_instance_id:"provider",completion_evidence_ref:"signed-completed"};
 for(const [reader,payload] of [[readConsultationReadiness,ready],[readProviderConsultationResult,completed]] as const){
  for(const body of [false,true]){
   let captured:AbortSignal|undefined,reads=0;
   const pending=reader(cfg,id,async(_,init)=>{
    captured=init.signal;reads++;assert.equal(init.redirect,"error");
    if(body)return {status:200,json:()=>new Promise(()=>{})};
    return new Promise(()=>{});
   });
   const rejected=assert.rejects(pending,/CONSULT_EVIDENCE_TIMEOUT/);
   await Promise.resolve();t.mock.timers.tick(8000);
   await rejected;assert.equal(captured?.aborted,true);assert.equal(reads,1);
   const fresh=await reader(cfg,id,async()=>({status:200,json:async()=>payload}));assert.equal(fresh.booking_id,id);
  }
 }
 await assert.rejects(readProviderConsultationResult(cfg,id,async()=>({status:200,json:async()=>({...completed,state:"SCHEDULED",completion_evidence_ref:17})})),/CONSULT_RESULT_INVALID/);
});

test("foreground read owner drops pre-background result and immediately coalesces one fresh signed read",async()=>{
 const {createNativeConsultationReadOwner}=await import("./consultation-journey-client.ts");
 const releases:Array<(value:typeof ready)=>void>=[],visible:Array<string>=[];let reads=0,stale=0,locked=false;
 const transport=async(_:string,init:{method:string;headers:Record<string,string>})=>{assert.equal(init.method,"GET");assert.equal(init.headers.Cookie,cfg.sessionCookie);reads++;const value=await new Promise<typeof ready>(resolve=>releases.push(resolve));return {status:200,json:async()=>value};};
 const next=()=>new Promise<void>(resolve=>setImmediate(resolve));
 const coordinator=createNativeConsultationReadOwner({foreground:true,mutationBusy:()=>locked,stale:()=>{stale++;},read:async(current)=>{const value=await readConsultationReadiness(cfg,id,transport);if(current())visible.push(value.booking_state);}});
 coordinator.request();assert.equal(reads,1);
 coordinator.foreground(false);coordinator.foreground(true);coordinator.request();assert.equal(reads,1);
 releases.shift()!(ready);await next();assert.deepEqual(visible,[]);assert.equal(reads,2);
 const completed={...ready,booking_state:"COMPLETED"};releases.shift()!(completed);await next();assert.deepEqual(visible,["COMPLETED"]);
 assert.equal(stale,2);
 locked=true;coordinator.foreground(false);coordinator.foreground(true);assert.equal(reads,2);
 locked=false;coordinator.request();assert.equal(reads,3);releases.shift()!(completed);await next();assert.deepEqual(visible,["COMPLETED","COMPLETED"]);
 coordinator.foreground(false);coordinator.request();assert.equal(reads,3);coordinator.dispose();coordinator.foreground(true);assert.equal(reads,3);
});
