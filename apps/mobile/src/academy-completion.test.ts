import assert from "node:assert/strict";
import test from "node:test";
import {
 academyCertificateHistory,academyCertificateVerificationAPI,academyPublicCertificatePath,
 academyCompletionCertificate,academyFinishWithReadback,academyPublicCertificateValid,requireAcademyCertificatePage,academyReadVerificationPath,academyCertificatePagePath,academyConfirmedCompletionPath,
} from "../../../packages/contracts/src/academy-completion.ts";

const selected={id:"owned-enrollment",version_id:"immutable-version"};
const progress={enrolled:{...selected,state:"COMPLETED",access_state:"ACTIVE",version_no:2},lessons:[{id:"lesson",completed:true}]};
const token="A".repeat(43);
const receipt={id:"owned-credential",enrollment_id:selected.id,version_id:selected.version_id,state:"ACTIVE",verification_url:"/v1/academy/certificates/verify/"+token,
 evidence_candidate_state:"PENDING_VERIFICATION",issued_at:"2026-12-24T09:00:00Z"} as const;
const credential={...receipt,course_title:"Course",course_version:2,learning_access_state:"ACTIVE"} as const;

test("certificate routes accept only a canonical opaque same-origin token",()=>{
 assert.equal(academyPublicCertificatePath(receipt.verification_url),"/academy/certificates/"+token);
 assert.equal(academyCertificateVerificationAPI(token),receipt.verification_url);
 for(const value of ["https://evil.example/"+token,"//evil.example/"+token,"/v1/academy/certificates/verify/"+token+"/../other","/v1/academy/certificates/verify/"+token+"?next=https://evil.example","/v1/academy/certificates/verify/"+token+"%2fother","/v1/academy/certificates/verify/short"]){
  assert.equal(academyPublicCertificatePath(value),null);
 }
 assert.equal(academyPublicCertificateValid({state:"ACTIVE",course_title:"Course",course_version:2,issued_at:receipt.issued_at,qualification_status:"NOT_GRANTED"}),true);
 assert.equal(academyPublicCertificateValid({state:"ACTIVE",course_title:"Course",course_version:2,issued_at:receipt.issued_at,qualification_status:"GRANTED"}),false);
});

test("signed history preserves historical credential and distinct revoked access without duplicate IDs",()=>{
 const historical={...credential,learning_access_state:"REVOKED"};
 assert.deepEqual(academyCertificateHistory({certificates:[historical]}),[historical]);
 for(const bad of [{...credential,verification_url:"https://evil.example"},{...credential,version_id:""},{...credential,state:"UNKNOWN"},{...credential,evidence_candidate_state:"VERIFIED"}]){
  assert.throws(()=>academyCertificateHistory({certificates:[bad]}));
 }
 assert.throws(()=>academyCertificateHistory({certificates:[credential,credential]}));
 assert.equal(academyCompletionCertificate(selected,progress,historical),null);
});

test("exact final completion requires current enrollment, actual lessons and durable matching receipt",async()=>{
 let commands=0,reads=0;
 const result=await academyFinishWithReadback(selected,()=>true,async()=>{commands++;return receipt;},
  async()=>{reads++;return progress;},async()=>{reads++;return credential;});
 assert.equal(commands,1);assert.equal(reads,2);assert.equal(result?.certificate?.id,receipt.id);assert.equal(result?.recovered,false);
 for(const bad of [
  {...credential,enrollment_id:"other"},
  {...credential,version_id:"other"},
  {...credential,course_version:3},
  {...credential,verification_url:"https://evil.example"},
  {...credential,state:"REVOKED"},
  {...credential,learning_access_state:"REVOKED"},
 ]){
  assert.equal((await academyFinishWithReadback(selected,()=>true,async()=>receipt,async()=>progress,async()=>bad))?.certificate,null);
 }
 assert.equal((await academyFinishWithReadback(selected,()=>true,async()=>({...receipt,id:"other"}),async()=>progress,async()=>credential))?.certificate,null);
 for(const invalid of [
  {...progress,lessons:[]},
  {...progress,lessons:[{id:"a",completed:false}]},
  {...progress,lessons:[{id:"a",completed:true},{id:"a",completed:true}]},
  {...progress,enrolled:{...progress.enrolled,access_state:"REVOKED"}},
  {...progress,enrolled:{...progress.enrolled,state:"ACTIVE"}},
 ]){
  assert.equal(academyCompletionCertificate(selected,invalid,credential),null);
 }
});

test("a lost completion response recovers by signed reads, never another write; stale identity cannot reopen",async()=>{
 let commands=0;
 const result=await academyFinishWithReadback(selected,()=>true,async()=>{commands++;throw new Error("lost reply");},
  async()=>progress,async()=>credential);
 assert.equal(commands,1);assert.equal(result?.certificate?.id,receipt.id);assert.equal(result?.recovered,true);
 let current=true,privateReads=0;
 assert.equal(await academyFinishWithReadback(selected,()=>current,async()=>{current=false;return receipt;},
  async()=>{privateReads++;return progress;},async()=>credential),null);
 assert.equal(privateReads,0);
 current=true;
 assert.equal(await academyFinishWithReadback(selected,()=>current,async()=>receipt,
  async()=>progress,async()=>{current=false;return credential;}),null);
 await assert.rejects(academyFinishWithReadback(selected,()=>true,async()=>{throw Object.assign(new Error("revoked session"),{status:401});},
  async()=>{privateReads++;return progress;},async()=>credential),/revoked session/);
 assert.equal(privateReads,0);
});

test("certificate pages require the signed owner and exact last-row continuation",()=>{
 const owner="00000000-0000-0000-0000-00000000b003";
 const rows=Array.from({length:20},(_,i)=>({...credential,id:"00000000-0000-0000-0000-"+String(i).padStart(12,"0"),enrollment_id:"enrollment-"+i}));
 const page={identity_id:owner,certificates:rows,next_cursor:rows.at(-1)!.id};
 assert.equal(requireAcademyCertificatePage(page,owner).next_cursor,page.next_cursor);
 assert.match(academyCertificatePagePath(page.next_cursor),/after=/);
 for(const bad of [{...page,identity_id:"foreign"},{...page,next_cursor:rows[0].id},{...page,certificates:rows.slice(0,19)},{certificates:rows}]){
  assert.throws(()=>requireAcademyCertificatePage(bad,owner));
 }
 assert.throws(()=>requireAcademyCertificatePage(page,owner,rows[0].id));
});
test("private verification uses current exact owner read, not cached public token",async()=>{
 const owner="00000000-0000-0000-0000-00000000b003";
 let reads=0,current=true;
 const historical={...credential,learning_access_state:"REVOKED",state:"REVOKED"} as const;
 const result=await academyReadVerificationPath(credential,owner,()=>current,async(path,headers)=>{
  reads++;assert.equal(path,"/v1/academy/enrollments/"+credential.enrollment_id+"/certificate");assert.equal(headers["X-Academy-Identity"],owner);
  return {...historical,identity_id:owner};
 });
 assert.equal(reads,1);assert.equal(result?.certificate.learning_access_state,"REVOKED");assert.equal(result?.path,"/academy/certificates/"+token);
 for(const exact of [credential,{...credential,identity_id:"other"},{...credential,identity_id:owner,id:"foreign"},{...credential,identity_id:owner,verification_url:"/v1/academy/certificates/verify/"+"B".repeat(43)}])
  await assert.rejects(academyReadVerificationPath(credential,owner,()=>true,async()=>exact));
 assert.equal(await academyReadVerificationPath(credential,owner,()=>current,async()=>{current=false;return {...credential,identity_id:owner};}),null);
});

test("strict completion old-node 404, surfaced redirects and definitive business/authority rejections never recover as success",async()=>{
 assert.equal(academyConfirmedCompletionPath(selected.id),"/v1/academy/enrollments/owned-enrollment/complete/confirmed-owner");
 assert.equal(academyConfirmedCompletionPath("one/two?x"),"/v1/academy/enrollments/one%2Ftwo%3Fx/complete/confirmed-owner");
 for(const status of [404,402,403,400,409,422,307,308,401]){
  let writes=0,reads=0;
  const rejected=Object.assign(new Error("completion denied"),{status});
  // Even if another device already completed the course, a known old-node
  // 404/denial is not a lost acknowledgement of this attempt.
  await assert.rejects(academyFinishWithReadback(selected,()=>true,
   async()=>{writes++;throw rejected;},
   async()=>{reads++;return progress;},async()=>{reads++;return credential;}),error=>error===rejected);
  assert.equal(writes,1);assert.equal(reads,0);
 }
});
test("an ambiguous server failure can still recover exact completion with one command and GET-only readback",async()=>{
 let writes=0,reads=0;
 const result=await academyFinishWithReadback(selected,()=>true,
  async()=>{writes++;throw Object.assign(new Error("connection failed after commit"),{status:503});},
  async()=>{reads++;return progress;},async()=>{reads++;return credential;});
 assert.equal(result?.certificate?.id,receipt.id);assert.equal(result?.recovered,true);assert.equal(writes,1);assert.equal(reads,2);
});
