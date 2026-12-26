import {test} from "node:test";
import assert from "node:assert/strict";
import {bankPaymentURL,requireBankHistory,requireBankStatus} from "../../../packages/contracts/src/academy-bank-purchase.ts";
import {nativeCoursePurchase} from "./mobile-academy-purchase.ts";
import {AcademyAccessError} from "./mobile-academy-session.ts";
const course="00000000-0000-0000-0000-000000000001",order="00000000-0000-0000-0000-000000000002",buyer="00000000-0000-0000-0000-000000000003";
const sent={order_id:order,course_id:course,course_title:"Course",ordered_at:"2026-01-01T00:00:00Z",amount_minor:10000,currency:"RUB",payment_state:"SENT",provider_reference_recorded:true,entitlement_active:false,requires_reconciliation:false,next_action:"CHECK_STATUS"};
const paid={...sent,payment_state:"SUCCEEDED",entitlement_active:true,entitlement_id:"00000000-0000-0000-0000-000000000004",next_action:"OPEN_COURSE"};
const created={...sent,payment_state:"CREATED",provider_reference_recorded:false,next_action:"CONTINUE_CHECKOUT"};
test("shared purchase evidence rejects false access, foreign order and unsafe URL",()=>{
 assert.equal(requireBankStatus(paid,course,order).next_action,"OPEN_COURSE");
 for(const bad of [{...sent,next_action:"OPEN_COURSE"},{...paid,entitlement_active:false},{...paid,entitlement_id:undefined},{...sent,amount_minor:-1},{...sent,currency:"USD"},{...sent,provider_reference_recorded:undefined}])assert.throws(()=>requireBankStatus(bad));
 assert.throws(()=>requireBankStatus(sent,order));
 assert.throws(()=>requireBankHistory({identity_id:buyer,orders:[sent,sent]}));
 for(const url of ["https://tbank.ru.evil.example/pay","https://tbank.ru@evil.example/pay","http://tbank.ru/pay","https://tbank.ru:444/pay","https://tbank.ru/pay#secret"])assert.throws(()=>bankPaymentURL(url));
 assert.equal(bankPaymentURL("https://securepay.tinkoff.ru/pay"),"https://securepay.tinkoff.ru/pay");
});
test("native recovery on another device is GET only for SENT/confirmed",async()=>{
 for(const expected of [sent,paid]){
  const calls:string[]=[];
  const result=await nativeCoursePurchase(async(path,method)=>{calls.push(method);
   if(path==="/v1/academy/bank/orders")return {identity_id:buyer,orders:[expected]};
   return expected;
  },course,false,()=>true,buyer);
  assert.equal(result?.status?.next_action,expected.next_action);assert.equal(result?.redirect,undefined);assert.ok(calls.every(method=>method==="GET"));
 }
});
test("native checkout creates at most one instruction, verifies owned status and recovers lost result",async()=>{
 for(const lose of [false,true]){
  let writes=0,stage=created;
  const result=await nativeCoursePurchase(async(path,method,body,headers)=>{
   if(method==="POST"){writes++;assert.deepEqual(body,{});assert.equal(headers?.["X-Checkout-Identity"],buyer);assert.equal(headers?.["Idempotency-Key"],"native-course-"+course);stage=sent;
    if(lose)throw new Error("lost reply");return {order_id:order,state:"SENT",payment_url:"https://securepay.tinkoff.ru/pay"};}
   if(path==="/v1/academy/bank/orders")return {identity_id:buyer,orders:[stage]};
   return stage;
  },course,false,()=>true,buyer);
  assert.equal(writes,1);assert.equal(result?.status?.payment_state,"SENT");
  assert.equal(result?.redirect,lose?undefined:"https://securepay.tinkoff.ru/pay");
 }
});
test("identity mismatch before checkout does not submit",async()=>{
 let writes=0;
 await assert.rejects(nativeCoursePurchase(async(_path,method)=>{if(method==="POST")writes++;return {identity_id:buyer,orders:[]};},course,false,()=>true,order),AcademyAccessError);
 assert.equal(writes,0);
});
test("404 on a new course creates one exact checkout; invalidated view does not",async()=>{
 let active=true,writes=0,lookups=0;
 const request=async(path:string,method:"GET"|"POST")=>{
  if(method==="POST"){writes++;return {order_id:order,state:"SENT",payment_url:"https://tbank.ru/pay"};}
  if(path==="/v1/academy/bank/orders")return {identity_id:buyer,orders:writes?[sent]:[]};
  if(++lookups===1){active=false;throw new AcademyAccessError(404,"not found");}
  return sent;
 };
 const result=await nativeCoursePurchase(request,course,false,()=>active,buyer);
 assert.equal(result,null);assert.equal(writes,0);
});

test("commercial notices are exact immutable history and never an external delivery claim",()=>{
 const notice={id:"00000000-0000-0000-0000-000000000005",purpose:"ACADEMY_ORDER_CREATED",created_at:sent.ordered_at,delivery_state:"TRANSPORT_NOT_CONFIGURED"};
 assert.deepEqual(requireBankStatus({...sent,notices:[notice]}).notices,[notice]);
 assert.deepEqual(requireBankStatus({...sent,notices:[]}).notices,[]);
 for(const bad of [{...notice,delivery_state:"DELIVERED"},{...notice,provider_reference:"private"},{...notice,purpose:"OTHER"},{...notice,created_at:"invalid"}])assert.throws(()=>requireBankStatus({...sent,notices:[bad]}));
 assert.throws(()=>requireBankStatus({...sent,notices:[notice,notice]}));
 assert.equal(requireBankStatus({...sent,notices:[{...notice,purpose:"ACADEMY_ACCESS_GRANTED"}]}).entitlement_active,false);
});
