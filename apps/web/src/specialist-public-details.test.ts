import {test} from "node:test";
import assert from "node:assert/strict";
import {requireOwnedPublicDetails,saveOwnedPublicDetails} from "../../../packages/contracts/src/specialist-public-details.ts";
const owner="11111111-1111-4111-8111-111111111111",profile="22222222-2222-4222-8222-222222222222",other="33333333-3333-4333-8333-333333333333";
const details={headline:"Первоначально",about:"",experience_years:3,languages:["ru"],limitations:[]};
const basis={identity_id:owner,profile_id:profile,revision:"a".repeat(64),details};
const changed={...basis,revision:"b".repeat(64),details:{...details,headline:"Другое устройство"}};
test("read-only reconciliation after exact signed save with lost ACK, no repeat",async()=>{
 let actual=basis,writes=0,reads=0;
 const desired={...details,headline:"Мой текст"};
 const result=await saveOwnedPublicDetails(basis,desired,()=>true,async()=>{reads++;return actual},async()=>{writes++;actual={...basis,revision:"c".repeat(64),details:desired};throw Error("lost ACK")});
 assert.equal(result?.confirmed,true);assert.equal(result?.conflict,false);assert.equal(reads,2);assert.equal(writes,1);
});
test("stale draft or conflicting post-write truth is never marked saved",async()=>{
 let writes=0,reads=0;
 const stale=await saveOwnedPublicDetails(basis,{...details,headline:"Черновик"},()=>true,async()=>changed,async()=>{writes++});
 assert.equal(stale?.conflict,true);assert.equal(stale?.confirmed,false);assert.equal(writes,0);
 const racing=await saveOwnedPublicDetails(basis,{...details,headline:"Черновик"},()=>true,async()=>++reads===1?basis:changed,async()=>{writes++;throw Object.assign(Error("changed"),{status:409})});
 assert.equal(racing?.conflict,true);assert.equal(racing?.confirmed,false);assert.equal(writes,1);
 const unchanged=await saveOwnedPublicDetails(basis,details,()=>true,async()=>basis,async()=>assert.fail("no-op must not write"));assert.equal(unchanged?.confirmed,true);
});
test("signed owner/profile and canonical details required; late scope is discarded",async()=>{
 for(const bad of [{...basis,identity_id:other},{...basis,profile_id:other},{...basis,revision:"unknown"},{...basis,details:{...details,experience_years:999}}])assert.throws(()=>requireOwnedPublicDetails(bad,owner,profile));
 let live=true,reads=0;
 const result=await saveOwnedPublicDetails(basis,{...details,headline:"Черновик"},()=>live,async()=>{reads++;return basis},async()=>{live=false});
 assert.equal(result,null);assert.equal(reads,1);
});
