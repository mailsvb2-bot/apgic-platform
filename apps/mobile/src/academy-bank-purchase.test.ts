import {test} from "node:test";
import assert from "node:assert/strict";
import {bankPaymentURL,requireBankHistory,requireBankStatus} from "../../../packages/contracts/src/academy-bank-purchase.ts";
import {nativeCoursePurchase,openNativePurchasedCourse} from "./mobile-academy-purchase.ts";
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

test("selected historical order is exact and cannot silently fall back to course checkout",async()=>{
 const calls:string[]=[];
 const {readNativeCourseOrder}=await import("./mobile-academy-purchase.ts");
 const request=async(path:string,method:"GET"|"POST",_body?:unknown,headers?:Record<string,string>)=>{
  calls.push(method+" "+path);
  if(path==="/v1/academy/bank/orders")return {identity_id:buyer,orders:[paid]};
  assert.equal(path,"/v1/academy/bank/orders/"+order);assert.equal(headers?.["X-Checkout-Identity"],buyer);return paid;
 };
 assert.equal((await readNativeCourseOrder(request,order,buyer,()=>true,course))?.order_id,order);
 assert.equal((await nativeCoursePurchase(request,course,false,()=>true,buyer,order))?.status?.next_action,"OPEN_COURSE");
 assert.ok(calls.every(call=>call.startsWith("GET ")));
 let writes=0;
 const unavailable=async(path:string,method:"GET"|"POST")=>{
  if(method==="POST")writes++;
  if(path==="/v1/academy/bank/orders")return {identity_id:buyer,orders:[]};
  throw new AcademyAccessError(404,"not found");
 };
 await assert.rejects(nativeCoursePurchase(unavailable,course,false,()=>true,buyer,order),AcademyAccessError);
 assert.equal(writes,0);
});
test("native personal history and detail use existing signed read boundary, deny stale owner and no write",async()=>{
 const {readNativePersonalCoursePurchases,readNativePersonalCourseOrder}=await import("./mobile-academy-purchase.ts");
 const {bankOrderDetailLink,bankOrderCatalogLink,bankOrderDetails}=await import("../../../packages/contracts/src/academy-bank-purchase.ts");
 const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic-owner"};
 const refund={...paid,entitlement_active:false,refund_state:"SUCCEEDED",refund_id:"00000000-0000-0000-0000-000000000005",refund_verified:true,next_action:"REFUNDED"};
 const send:typeof fetch=async(url,init)=>{
  assert.equal(init?.method,"GET");assert.equal(init?.body,undefined);assert.equal(new Headers(init?.headers).get("Cookie"),session.sessionCookie);
  if(String(url).endsWith("/orders"))return new Response(JSON.stringify({identity_id:buyer,orders:[refund]}));
  assert.equal(url,session.baseURL+"/v1/academy/bank/orders/"+order);
  if(new Headers(init?.headers).get("X-Checkout-Identity")!==buyer)return new Response(null,{status:403});
  return new Response(JSON.stringify(refund));
 };
 assert.equal((await readNativePersonalCoursePurchases(session,buyer,"",()=>true,send))?.orders[0].order_id,order);
 const exact=await readNativePersonalCourseOrder(session,buyer,order,()=>true,send);
 assert.equal(exact?.next_action,"REFUNDED");assert.ok(bankOrderDetails(exact!).includes("Возврат подтверждён сервером."));
 assert.equal(bankOrderCatalogLink(exact!),null);assert.match(bankOrderDetailLink(order),new RegExp(order));
 await assert.rejects(readNativePersonalCourseOrder(session,course,order,()=>true,send),AcademyAccessError);
 let current=true,release!:(r:Response)=>void;
 const pending=readNativePersonalCourseOrder(session,buyer,order,()=>current,async()=>new Promise<Response>(r=>release=r));
 current=false;release(new Response(JSON.stringify({identity_id:buyer,orders:[refund]})));await assert.rejects(pending,/PERSONAL_SESSION_CHANGED/);
});

test("signed native personal order does not depend on history availability, never returns a different order",async()=>{
 const {readNativePersonalCourseOrder,readNativePersonalCoursePurchases}=await import("./mobile-academy-purchase.ts");
 const session={baseURL:"https://apgic.example",sessionCookie:"session=fixture"};
 const paths:string[]=[];
 const send:typeof fetch=async(url,init)=>{
  const path=new URL(String(url)).pathname;paths.push(path);
  assert.equal(init?.method,"GET");assert.equal(init?.redirect,"error");
  assert.equal(new Headers(init?.headers).get("X-Checkout-Identity"),buyer);
  if(path==="/v1/academy/bank/orders")return new Response(null,{status:503});
  return new Response(JSON.stringify(paid));
 };
 await assert.rejects(readNativePersonalCoursePurchases(session,buyer,"",()=>true,send),error=>error instanceof AcademyAccessError&&error.status===503);
 assert.equal((await readNativePersonalCourseOrder(session,buyer,order,()=>true,send))?.next_action,"OPEN_COURSE");
 assert.deepEqual(paths,["/v1/academy/bank/orders","/v1/academy/bank/orders/"+order]);
 await assert.rejects(readNativePersonalCourseOrder(session,buyer,order,()=>true,async()=>new Response(JSON.stringify({...paid,order_id:course}))));
 await assert.rejects(readNativePersonalCourseOrder(session,buyer,order,()=>true,async()=>new Response(null,{status:404})));
});
test("owner history changed after selected exact detail: refund preempts stale access status",async()=>{
 const refund={...paid,entitlement_active:false,refund_state:"SUCCEEDED",refund_id:"00000000-0000-0000-0000-000000000005",refund_verified:true,next_action:"REFUNDED"};
 let histories=0;
 const result=await nativeCoursePurchase(async(path,method)=>{
  assert.equal(method,"GET");
  if(path==="/v1/academy/bank/orders")return {identity_id:buyer,orders:[++histories===4?refund:paid]};
  assert.equal(path,"/v1/academy/bank/orders/"+order);return paid;
 },course,true,()=>true,buyer,order);
 assert.equal(result?.history.orders[0].next_action,"REFUNDED");
 assert.equal(result?.status?.next_action,"REFUNDED");
 assert.equal(result?.status?.entitlement_active,false);
 assert.equal(result?.redirect,undefined);
});


test("original capture and access recovery evidence distinguish missing, active and revoked without new checkout",()=>{
 const evidence={attempt_id:"00000000-0000-0000-0000-000000000005",payment_verified:true,capture_confirmed_at:"2026-01-01T00:01:00Z"};
 const missing={...paid,...evidence,entitlement_active:false,entitlement_id:undefined,access_recovery_state:"RESTORE_ELIGIBLE",next_action:"WAIT_ACCESS"};
 assert.equal(requireBankStatus(missing).access_recovery_state,"RESTORE_ELIGIBLE");
 const revoked={...paid,...evidence,entitlement_active:false,access_recovery_state:"ACCESS_REVOKED",next_action:"WAIT_ACCESS"};assert.equal(requireBankStatus(revoked).access_recovery_state,"ACCESS_REVOKED");
 for(const row of [{...missing,payment_verified:false},{...missing,entitlement_id:paid.entitlement_id},{...missing,refund_state:"REQUESTED",refund_id:order,next_action:"WAIT_REFUND"},{...revoked,entitlement_id:undefined},{...paid,...evidence,access_recovery_state:"RESTORE_ELIGIBLE"}])assert.throws(()=>requireBankStatus(row));
 assert.equal(requireBankStatus({...paid,...evidence,access_recovery_state:"ACCESS_ACTIVE"}).access_recovery_state,"ACCESS_ACTIVE");
});


const testVersion="00000000-0000-0000-0000-000000000023";
const testEnrollment={id:"00000000-0000-0000-0000-000000000022",version_id:testVersion,identity_id:buyer,course_id:course,entitlement_id:paid.entitlement_id,state:"ACTIVE",access_state:"ACTIVE"};
const currentCatalog={courses:[{id:course,version_id:testVersion,access_mode:"PAID"}]};

test("native historical purchase opens exact existing enrollment by GET, first enrollment selects explicit version",async()=>{
 let writes=0,historyReads=0,committed=false,historyVersion="";
 const request=async(path:string,method:"GET"|"POST",body?:unknown,headers?:Record<string,string>)=>{
  if(path==="/v1/academy/courses")return currentCatalog;
  assert.equal(headers?.["X-Checkout-Identity"],buyer);
  if(method==="POST"){writes++;assert.equal(path,"/v1/academy/courses/"+course+"/enroll-purchase");assert.deepEqual(body,{order_id:order,entitlement_id:paid.entitlement_id,version_id:testVersion});committed=true;return testEnrollment;}
  if(path.includes("/enroll-purchase?")){if(!committed)throw new AcademyAccessError(404,"not found","ACADEMY_NOT_FOUND");return {...testEnrollment,version_id:historyVersion||testVersion};}
  if(path==="/v1/academy/bank/orders"){historyReads++;return {identity_id:buyer,orders:[]};}
  assert.equal(path,"/v1/academy/bank/orders/"+order);return paid;
 };
 assert.equal((await openNativePurchasedCourse(request,order,course,buyer,()=>true))?.id,testEnrollment.id);
 assert.equal(writes,1);assert.equal(historyReads,2);
 historyVersion="00000000-0000-0000-0000-000000000024";
 assert.equal((await openNativePurchasedCourse(request,order,course,buyer,()=>true))?.version_id,historyVersion);
 assert.equal(writes,1); // historical receipt never repeats POST or chooses the latest
 for(const returned of [{...testEnrollment,identity_id:course},{...testEnrollment,entitlement_id:course},{...testEnrollment,state:"REVOKED"},{...testEnrollment,course_id:buyer},{...testEnrollment,version_id:"bad"}]){
  await assert.rejects(openNativePurchasedCourse(async(path,method,body,headers)=>path.includes("/enroll-purchase?")?returned:request(path,method,body,headers),order,course,buyer,()=>true),/Зачисление по исходной покупке/);
 }
 for(const failure of [new Error("lost response"),new AcademyAccessError(404,"old server")]){
  let attempts=0;committed=false;
  await assert.rejects(openNativePurchasedCourse(async(path,method,body,headers)=>{if(method==="POST"){attempts++;throw failure;}return request(path,method,body,headers);},order,course,buyer,()=>true));
  assert.equal(attempts,1);
 }
 for(const failure of [new AcademyAccessError(409,"ambiguous"),new AcademyAccessError(403,"foreign"),new AcademyAccessError(404,"old read route"),new AcademyAccessError(405,"old method"),new AcademyAccessError(404,"gateway","ROUTE_NOT_FOUND"),new Error("network")]){
  let attempts=0;
  await assert.rejects(openNativePurchasedCourse(async(path,method,body,headers)=>{if(method==="POST")attempts++;if(path.includes("/enroll-purchase?"))throw failure;return request(path,method,body,headers);},order,course,buyer,()=>true));
  assert.equal(attempts,0);
 }
});

test("historical refund, foreign or mismatched order, and invalidated native view do not enroll",async()=>{
 const refunded={...paid,entitlement_active:false,refund_state:"SUCCEEDED",refund_id:"00000000-0000-0000-0000-000000000005",refund_verified:true,next_action:"REFUNDED"};
 for(const mode of ["foreign","wrong-course","refund","wait-refund","missing","stale"]){
  let writes=0,reads=0,current=true;
  const request=async(path:string,method:"GET"|"POST")=>{
   if(method==="POST"){writes++;throw Error("unexpected write");}
   if(path==="/v1/academy/bank/orders")return {identity_id:mode==="foreign"?course:buyer,orders:++reads===2&&mode==="refund"?[refunded]:[]};
   if(mode==="missing")throw new AcademyAccessError(404,"not found");
   if(mode==="stale")current=false;
   if(mode==="wait-refund")return {...paid,refund_state:"REQUESTED",refund_id:buyer,next_action:"WAIT_REFUND"};
   return mode==="wrong-course"?{...paid,course_id:buyer}:paid;
  };
  const promise=openNativePurchasedCourse(request,order,course,buyer,()=>current);
  if(mode==="stale")assert.equal(await promise,null);else await assert.rejects(promise);
  assert.equal(writes,0,mode);
 }
});

test("lost committed purchase enrollment response is recovered without another write",async()=>{
 const enrollment={id:"00000000-0000-0000-0000-000000000022",version_id:"00000000-0000-0000-0000-000000000023",identity_id:buyer,course_id:course,entitlement_id:paid.entitlement_id,state:"ACTIVE",access_state:"ACTIVE"};
 let committed=false,writes=0,reads=0;
 const result=await openNativePurchasedCourse(async(path,method)=>{
  if(method==="POST"){writes++;committed=true;throw Error("lost acknowledged enrollment");}
  if(path.includes("/enroll-purchase?")){reads++;if(!committed)throw new AcademyAccessError(404,"missing","ACADEMY_NOT_FOUND");assert.equal(new URL("http://x"+path).searchParams.get("version_id"),testVersion);return enrollment;}
  if(path==="/v1/academy/courses")return currentCatalog;
  if(path==="/v1/academy/bank/orders")return {identity_id:buyer,orders:[paid]};
  return paid;
 },order,course,buyer,()=>true);
 assert.equal(result?.id,enrollment.id);assert.equal(writes,1);assert.equal(reads,2);
});


test("ambiguous purchase cannot fabricate success without exact current readback",async()=>{
 const enrollment={id:"00000000-0000-0000-0000-000000000022",version_id:"00000000-0000-0000-0000-000000000023",identity_id:buyer,course_id:course,entitlement_id:paid.entitlement_id,state:"ACTIVE",access_state:"ACTIVE"};
 for(const mode of ["foreign","missing","refund","absent-course","invalidate"]){
  let current=true,writes=0,reads=0;
  const operation=openNativePurchasedCourse(async(path,method)=>{
   if(method==="POST"){writes++;if(mode==="invalidate")current=false;throw Error("lost ACK");}
   if(path.includes("/enroll-purchase?")){reads++;if(reads===1)throw new AcademyAccessError(404,"missing","ACADEMY_NOT_FOUND");if(mode==="foreign")throw new AcademyAccessError(403,"owner changed");if(mode==="missing")throw new AcademyAccessError(404,"not committed");if(mode==="refund")throw new AcademyAccessError(402,"revoked");return {...enrollment,course_id:undefined};}
   if(path==="/v1/academy/courses")return currentCatalog;
   return path==="/v1/academy/bank/orders"?{identity_id:buyer,orders:[paid]}:paid;
  },order,course,buyer,()=>current);
  if(mode==="invalidate"){assert.equal(await operation,null);assert.equal(reads,1);}else{await assert.rejects(operation);assert.equal(reads,2);}
  assert.equal(writes,1);
 }
});
