import assert from "node:assert/strict";
import test from "node:test";
import {
 academyCertificateHistory,academyCertificateVerificationAPI,academyPublicCertificatePath,
 academyCompletionCertificate,academyFinishWithReadback,academyPublicCertificateValid,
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
