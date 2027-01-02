import {readAcademyCatalogPage} from "../../../packages/contracts/src/academy-public-catalog.ts";
import {bankUUID,bankPaymentURL,bankOrderDetailPath,requireBankHistory,requireBankStatus,confirmPurchasedEnrollment,type PurchasedEnrollment,type BankHistory,type BankStatus,type BankRedirect} from "../../../packages/contracts/src/academy-bank-purchase.ts";
import {readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";
import {academyReadWithDeadline,AcademyAccessError,academySessionRejected} from "./mobile-academy-session.ts";

type Request=(path:string,method:"GET"|"POST",body?:unknown,headers?:Record<string,string>,signal?:AbortSignal)=>Promise<unknown>;
export async function readNativeCoursePurchases(request:Request,cursor="",signal?:AbortSignal,identity?:string):Promise<BankHistory>{
 if(cursor&&!bankUUID.test(cursor))throw new Error("Некорректная страница покупок.");
 return requireBankHistory(await request("/v1/academy/bank/orders"+(cursor?"?cursor="+encodeURIComponent(cursor):""),"GET",undefined,identity?{"X-Checkout-Identity":identity}:undefined,signal));
}
export async function readNativeCourseOrder(request:Request,order:string,identity:string,current:()=>boolean,expectedCourse?:string):Promise<BankStatus|null>{
 if(!bankUUID.test(identity)||!current())return null;
 const path=bankOrderDetailPath(order);
 const read=<T,>(fn:(signal:AbortSignal)=>Promise<T>)=>academyReadWithDeadline(fn,10000);
 const owner=await read(signal=>readNativeCoursePurchases(request,"",signal,identity));
 if(!current())return null;
 if(owner.identity_id!==identity)throw new AcademyAccessError(403,"Сессия изменена.");
 const row=requireBankStatus(await read(signal=>request(path,"GET",undefined,{"X-Checkout-Identity":identity},signal)),expectedCourse,order);
 if(!current())return null;
 const after=await read(signal=>readNativeCoursePurchases(request,"",signal,identity));
 if(!current())return null;
 if(after.identity_id!==identity)throw new AcademyAccessError(403,"Сессия изменена.");
 const latest=after.orders.find(item=>item.order_id===order);
 return latest?requireBankStatus(latest,expectedCourse??row.course_id,order):row;
}
// Opening a verified historical purchase is not checkout. Never fall back to
// the legacy enrollment route or automatically repeat an ambiguous POST.
export async function openNativePurchasedCourse(request:Request,order:string,course:string,identity:string,current:()=>boolean):Promise<PurchasedEnrollment|null>{
 if(!current())return null;
 const row=await readNativeCourseOrder(request,order,identity,current,course);
 if(!current())return null;
 if(!row)throw Error("Доступ по исходной покупке не подтверждён.");
 return confirmPurchasedEnrollment(row,course,identity,current,
  input=>academyReadWithDeadline(signal=>request(input.path,"POST",input.body,input.headers,signal),15000),
  (path,headers)=>academyReadWithDeadline(signal=>request(path,"GET",undefined,headers,signal),10000),
  async()=>{
   const page=await readAcademyCatalogPage<{id:string;version_id:string;access_mode?:string}>(path=>academyReadWithDeadline(signal=>request(path,"GET",undefined,undefined,signal),10000),{selected:course});
   const selected=page.courses[0];
   if(!selected||selected.id!==course||selected.access_mode!=="PAID"||!bankUUID.test(selected.version_id))throw Error("Выбранная версия курса недоступна.");
   return selected.version_id;
  });
}
export type NativePurchaseOutcome={history:BankHistory;status:BankStatus|null;redirect?:string};
export async function nativeCoursePurchase(request:Request,course:string,readOnly:boolean,current:()=>boolean,expectedIdentity?:string|null,expectedOrder?:string):Promise<NativePurchaseOutcome|null>{
 if(!bankUUID.test(course)||!current())return null;
 const coursePath="/v1/academy/courses/"+encodeURIComponent(course);
 const read=<T,>(fn:(signal:AbortSignal)=>Promise<T>)=>academyReadWithDeadline(fn,10000);
 const owner=await read(signal=>readNativeCoursePurchases(request,"",signal));
 if(!current())return null;
 if(expectedIdentity&&expectedIdentity!==owner.identity_id)throw new AcademyAccessError(403,"Сессия изменена.");
 const byCourse=async()=>{try{return requireBankStatus(await read(signal=>request(coursePath+"/checkout/status","GET",undefined,{"X-Checkout-Identity":owner.identity_id},signal)),course);}
  catch(error){if(error instanceof AcademyAccessError&&error.status===404)return null;throw error;}};
 if(expectedOrder&&!bankUUID.test(expectedOrder))throw new Error("Некорректный номер покупки.");
 const byOrder=async()=>expectedOrder?readNativeCourseOrder(request,expectedOrder,owner.identity_id,current,course):byCourse();
 let status=await byOrder();
 if(!current())return null;
 const finish=async(redirect?:string)=>{
  const history=await read(signal=>readNativeCoursePurchases(request,"",signal));
  if(!current())return null;
  if(history.identity_id!==owner.identity_id)throw new AcademyAccessError(403,"Сессия изменена.");
  const listedRow=history.orders.find(row=>row.order_id===status?.order_id);
  const listed=listedRow?requireBankStatus(listedRow,course,status?.order_id):null;
  const exact=listed??(redirect&&status?await readNativeCourseOrder(request,status.order_id,owner.identity_id,current,course):null);
  if(!current())return null;
  return {history,status:exact??status,...(redirect&&exact?.course_id===course&&exact.payment_state==="SENT"&&!exact.requires_reconciliation?{redirect}:{})};
 };
 if(readOnly||(status&&status.next_action!=="CONTINUE_CHECKOUT"))return finish();
 if(expectedOrder&&!status)throw new Error("Исходный заказ недоступен.");
 try{
  // Stable per-course key survives loss of all local storage. The server
  // separately serializes buyer/product and permits Init only for CREATED.
  const result=await academyReadWithDeadline(signal=>request(coursePath+"/checkout","POST",{},{"Idempotency-Key":"native-course-"+course,"X-Checkout-Identity":owner.identity_id},signal),15000) as BankRedirect;
  if(!result||!bankUUID.test(result.order_id)||result.state!=="SENT"||(status&&status.order_id!==result.order_id))throw new Error("Платёжная форма не подтверждена.");
  const redirect=bankPaymentURL(result.payment_url);
  status=requireBankStatus(await read(signal=>request(bankOrderDetailPath(result.order_id),"GET",undefined,{"X-Checkout-Identity":owner.identity_id},signal)),course,result.order_id);
  if(!current())return null;
  if(status.payment_state!=="SENT")return finish();
  return finish(redirect);
 }catch(error){
  if(!current())return null;
  if(academySessionRejected(error))throw error;
  // Ambiguous write result: one read-only recovery, never a repeated Init.
  status=await byOrder();
  if(!status)throw error;
  return finish();
 }
}

// The personal panel uses the same signed native request owner and only the
// bounded read surfaces. It cannot issue checkout, entitlement or PSP writes.
function personalPurchaseRequest(session:PersonalSession,current:()=>boolean,send:typeof fetch):Request{
 return async(path,method,body,headers,signal)=>{
  const response=await readPersonalSessionJSON(session,path,{method,...(body===undefined?{}:{body:JSON.stringify(body)}),headers,signal,redirect:"error"},current,send);
  if(!response.ok)throw new AcademyAccessError(response.status,"Покупка недоступна.");
  return response.value;
 };
}
export async function readNativePersonalCoursePurchases(session:PersonalSession,identity:string,cursor:string,current:()=>boolean,send:typeof fetch=fetch):Promise<BankHistory|null>{
 if(!bankUUID.test(identity)||!current())return null;
 const history=await academyReadWithDeadline(signal=>readNativeCoursePurchases(personalPurchaseRequest(session,current,send),cursor,signal,identity),10000);
 if(!current())return null;
 if(history.identity_id!==identity)throw new AcademyAccessError(403,"Сессия изменена.");
 return history;
}
export async function readNativePersonalCourseOrder(session:PersonalSession,identity:string,order:string,current:()=>boolean,send:typeof fetch=fetch):Promise<BankStatus|null>{
 // This read-only view already has the confirmed signed personal identity.
 // The exact endpoint checks that identity and owns the canonical order read.
 // A paginated history outage must not hide an independently verified order.
 if(!bankUUID.test(identity)||!current())return null;
 const path=bankOrderDetailPath(order);
 const request=personalPurchaseRequest(session,current,send);
 const raw=await academyReadWithDeadline(signal=>request(path,"GET",undefined,{"X-Checkout-Identity":identity},signal),10000);
 if(!current())return null;
 return requireBankStatus(raw,undefined,order);
}
