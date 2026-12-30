import test from "node:test";
import assert from "node:assert/strict";
import {authorCohortIntent,confirmAuthorCohort,requireAuthorCohortReceipt} from "../../../packages/contracts/src/academy-author-cohort.ts";
const owner="11111111-1111-4111-8111-111111111111",version="22222222-2222-4222-8222-222222222222",requestID="33333333-3333-4333-8333-333333333333",id="44444444-4444-4444-8444-444444444444";
const intent=authorCohortIntent(owner,version,requestID,{label:" Example ",capacity:20,starts_at:"2027-01-01T10:00:00Z",enrollment_closes_at:null});
const receipt={identity_id:owner,request_id:requestID,cohort:{id,version_id:version,label:"Example",capacity:20,members:0,starts_at:intent.input.starts_at}};
test("lost cohort ACK reconciles exact owned creation; read-only retry sends no POST",async()=>{
 let writes=0,reads=0,drop=true;
 const request=async(path:string,body:unknown,headers:Record<string,string>)=>{
  assert.equal(headers["X-Academy-Identity"],owner);assert.equal(headers["Idempotency-Key"],requestID);
  if(body){writes++;assert.deepEqual(body,intent.input);throw Error("discarded ACK");}
  reads++;assert.ok(path.endsWith("?request_id="+requestID));if(drop){drop=false;throw Object.assign(Error("unavailable"),{status:503});}return receipt;
 };
 await assert.rejects(confirmAuthorCohort(intent,request,()=>true));
 const saved=await confirmAuthorCohort(intent,request,()=>true,true);assert.equal(saved?.id,id);assert.equal(writes,1);assert.equal(reads,2);
});
test("exact receipt rejects foreign owner, changed version, changed body and stale context",async()=>{
 for(const bad of [{...receipt,identity_id:id},{...receipt,request_id:id},{...receipt,cohort:{...receipt.cohort,version_id:id}},{...receipt,cohort:{...receipt.cohort,capacity:19}},{...receipt,cohort:{...receipt.cohort,starts_at:"invalid"}}])assert.throws(()=>requireAuthorCohortReceipt(bad,intent));
 let current=true,writes=0;
 const result=await confirmAuthorCohort(intent,async(_path,body)=>{if(body){writes++;current=false;}return receipt;},()=>current);
 assert.equal(result,null);assert.equal(writes,1);
});
