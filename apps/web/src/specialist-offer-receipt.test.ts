import {test} from "node:test";
import assert from "node:assert/strict";
import {confirmSpecialistOffer,confirmSpecialistOfferPause,requireSpecialistOfferReceipt,specializeOfferIntent,type SpecialistOffer} from "../../../packages/contracts/src/specialist-offer-receipt.ts";
const owner="11111111-1111-4111-8111-111111111111",key="22222222-2222-4222-8222-222222222222",product="33333333-3333-4333-8333-333333333333",id="44444444-4444-4444-8444-444444444444";
const intent=specializeOfferIntent(owner,key,product,"anxiety",250000);
const offer:SpecialistOffer={id,product_id:product,topic_id:"anxiety",price_minor:250000,currency:"RUB",state:"ACTIVE"};
test("immutable owner offer acknowledgement recovery uses exactly one keyed write",async()=>{
 const calls:string[]=[];
 const got=await confirmSpecialistOffer(async(path,body,headers)=>{
  assert.equal(headers["X-Specialist-Schedule-Identity"],owner);calls.push(path);
  if(body!==undefined){assert.equal(headers["Idempotency-Key"],key);assert.deepEqual(body,{product_id:product,topic_id:"anxiety",price_minor:250000});throw Error("lost acknowledgement")}
  return {identity_id:owner,request_id:key,offer};
 },intent,()=>true);
 assert.deepEqual(got,offer);assert.deepEqual(calls,["/v1/specialist/offers/confirmed-owner","/v1/specialist/offers/confirmed-owner?request_id="+key]);
 assert.throws(()=>requireSpecialistOfferReceipt({identity_id:owner,request_id:key,offer:{...offer,price_minor:100}},owner,undefined,intent));
 assert.throws(()=>requireSpecialistOfferReceipt({identity_id:id,request_id:key,offer},owner,undefined,intent));
});
test("paused historical keyed receipt cannot recreate a new active offer", async()=>{
 let writes=0;const actual={...offer,state:"PAUSED"};
 const result=await confirmSpecialistOffer(async(path,body)=>{if(body!==undefined)writes++;return {identity_id:owner,request_id:key,offer:actual}},intent,()=>true,true);
 assert.equal(writes,0);assert.equal(result?.state,"PAUSED");
});
test("pause reads exact immutable row, not another active offer",async()=>{
 let writes=0;
 const actual=await confirmSpecialistOfferPause(async(path,body)=>{if(body!==undefined){writes++;throw Error("lost ACK")};assert.equal(path,"/v1/specialist/offers/"+id+"/confirmed-owner");return {identity_id:owner,offer:{...offer,state:"PAUSED"}}},owner,offer,()=>true);
 assert.equal(writes,1);assert.equal(actual?.state,"PAUSED");
 await assert.rejects(()=>confirmSpecialistOfferPause(async()=>({identity_id:owner,offer:{...offer,id:key,state:"PAUSED"}}),owner,offer,()=>true,true));
});
