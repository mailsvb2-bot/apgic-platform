import assert from "node:assert/strict";
import test from "node:test";
import {createConsultationViewAuthority} from "../../../packages/contracts/src/consultation-access.ts";
import {readPersonalSessionJSON} from "./client-personal-session.ts";
const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic-owner"};
test("personal history and deletion factor use one signed session and no cache",async()=>{
  for(const [path,method,value] of [
    ["/v1/client/personal?history_cursor=old","GET",undefined],
    ["/v1/client/account-deletion-requests/factor/enroll","POST",{acknowledge:true}],
    ["/v1/client/account-deletion-requests/reconfirm","POST",{confirm:true}],
  ] as const){
    const send=(async(url,options)=>{
      assert.equal(url,session.baseURL+path);
      assert.equal(options?.credentials,"include");assert.equal(options?.cache,"no-store");
      assert.equal(new Headers(options?.headers).get("Cookie"),session.sessionCookie);
      assert.equal(options?.method,method);
      if(value)assert.deepEqual(JSON.parse(String(options?.body)),value);
      return new Response(JSON.stringify({id:"synthetic-receipt"}),{status:200});
    }) as typeof fetch;
    const result=await readPersonalSessionJSON(session,path,{method,...(value?{body:JSON.stringify(value)}:{})},()=>true,send);
    assert.deepEqual(result.value,{id:"synthetic-receipt"});
  }
});
test("stale 401 from previous account cannot trigger a new fetch using that account",async()=>{
  const authority=createConsultationViewAuthority();
  let resolve!: (r:Response)=>void,calls=0;
  const send=(async()=>{calls++;return await new Promise<Response>(r=>resolve=r);}) as typeof fetch;
  const pending=readPersonalSessionJSON(session,"/v1/client/personal?history_cursor=old",{},authority.capture(),send);
  authority.invalidate();resolve(new Response(null,{status:401}));
  await assert.rejects(pending,/PERSONAL_SESSION_CHANGED/);
  assert.equal(calls,1);
});
test("stale first-time factor secret cannot be revealed after account change during JSON parse",async()=>{
  const authority=createConsultationViewAuthority();
  let release!: (v:unknown)=>void;
  let entered!: ()=>void;
  const parsing=new Promise<void>(r=>entered=r);
  const send=(async()=>({ok:true,status:200,json:()=>{entered();return new Promise<unknown>(r=>release=r);}} as Response)) as typeof fetch;
  const pending=readPersonalSessionJSON(session,"/v1/client/account-deletion-requests/factor/enroll",{method:"POST"},authority.capture(),send);
  await parsing;authority.invalidate();release({secret_base32:"synthetic-secret"});
  await assert.rejects(pending,/PERSONAL_SESSION_CHANGED/);
});
test("invalid session or cross-origin path must not issue account-management commands",async()=>{
  const send=(()=>{assert.fail("request escaped current client authority");}) as typeof fetch;
  await assert.rejects(readPersonalSessionJSON(session,"/v1/client/account-deletion-requests/reconfirm",{method:"POST"},()=>false,send),/PERSONAL_SESSION_CHANGED/);
  for(const path of ["https://other.example/v1/client/personal","//other.example/v1/client/personal","/v1/client/../../admin"])
    await assert.rejects(readPersonalSessionJSON(session,path,{},()=>true,send),/PERSONAL_REQUEST_INVALID/);
});
