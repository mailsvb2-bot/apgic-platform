import assert from "node:assert/strict";
import test from "node:test";
import {saveConfirmedPersonalPreferences,recordConfirmedPersonalCheckIn} from "../../../packages/contracts/src/client-personal-mutations.ts";
const owner="11111111-1111-4111-8111-111111111111",foreign="22222222-2222-4222-8222-222222222222",booking="33333333-3333-4333-8333-333333333333";
const before={display_name:"",locale:"ru" as const,time_zone:"Europe/Moscow",updated_at:"2026-01-01T00:00:00.000001Z"};
const desired={...before,time_zone:"UTC"};
const actual={...desired,updated_at:"2026-01-01T00:00:00.000002Z"};
const reply=(status:number,value:unknown)=>({status,ok:status>=200&&status<300,value});
const view=(id:string)=>({identity_id:id,as_of:actual.updated_at,preferences:actual,upcoming:[],history:[],requests:[]});
test("preferences strict route sends exact prior microseconds and owner",async()=>{
 const result=await saveConfirmedPersonalPreferences(async(path,init)=>{
  assert.equal(path,"/v1/client/personal/preferences/confirmed-owner");assert.equal(init.redirect,"error");
  assert.equal(new Headers(init.headers).get("X-Client-Personal-Identity"),owner);
  const x=JSON.parse(String(init.body));assert.deepEqual(x.expected,before);assert.equal(x.preferences.updated_at,undefined);
  return reply(200,actual);
 },owner,before,desired);
 assert.deepEqual(result,actual);
});
test("old-node 404 and conflict never fall back or readback success",async()=>{
 for(const status of [301,302,303,307,308,404,409,403]){
  let count=0;
  await assert.rejects(saveConfirmedPersonalPreferences(async()=>{count++;return reply(status,null);},owner,before,desired));
  assert.equal(count,1);
 }
});
test("lost preference acknowledgement only reads exact owner",async()=>{
 for(const id of [owner,foreign]){
  const calls:string[]=[];
  const work=saveConfirmedPersonalPreferences(async(path,init)=>{
   calls.push(path);assert.equal(init.redirect,"error");
   if(init.method==="PUT")throw Error("lost ACK");
   assert.equal(init.method,undefined);return reply(200,view(id));
  },owner,before,desired);
  if(id===owner)assert.deepEqual(await work,actual);else await assert.rejects(work);
  assert.deepEqual(calls,["/v1/client/personal/preferences/confirmed-owner","/v1/client/personal"]);
 }
});
test("check-in lost acknowledgement recovers exact record, never another POST",async()=>{
 const input={booking_id:booking,progress_code:"UNSURE" as const,match_satisfaction:4};
 const methods:string[]=[];
 const receipt=await recordConfirmedPersonalCheckIn(async(path,init)=>{
  methods.push(init.method??"GET");assert.equal(init.redirect,"error");
  if(init.method==="POST")return reply(503,null);
  assert.equal(path,"/v1/client/personal/check-ins/"+booking+"/confirmed-owner");
  assert.equal(new Headers(init.headers).get("X-Client-Personal-Identity"),owner);
  return reply(200,{...input,recorded_at:actual.updated_at});
 },owner,input);
 assert.deepEqual(receipt,{...input,recorded_at:actual.updated_at});
 assert.deepEqual(methods,["POST","GET"]);
 await assert.rejects(recordConfirmedPersonalCheckIn(async(_path,init)=>init.method==="POST"?reply(503,null):reply(200,{...input,match_satisfaction:5,recorded_at:actual.updated_at}),owner,input));
 for(const status of [301,302,303,307,308,404,409,403]){
  let calls=0;await assert.rejects(recordConfirmedPersonalCheckIn(async()=>{calls++;return reply(status,null);},owner,input));assert.equal(calls,1);
 }
});
