import {bankUUID,bankPaymentURL,requireBankHistory,requireBankStatus,type BankHistory,type BankStatus,type BankRedirect} from "../../../packages/contracts/src/academy-bank-purchase.ts";
import {academyReadWithDeadline,AcademyAccessError,academySessionRejected} from "./mobile-academy-session.ts";

type Request=(path:string,method:"GET"|"POST",body?:unknown,headers?:Record<string,string>,signal?:AbortSignal)=>Promise<unknown>;
export async function readNativeCoursePurchases(request:Request,cursor="",signal?:AbortSignal):Promise<BankHistory>{
 if(cursor&&!bankUUID.test(cursor))throw new Error("Некорректная страница покупок.");
 return requireBankHistory(await request("/v1/academy/bank/orders"+(cursor?"?cursor="+encodeURIComponent(cursor):""),"GET",undefined,undefined,signal));
}
export type NativePurchaseOutcome={history:BankHistory;status:BankStatus|null;redirect?:string};
export async function nativeCoursePurchase(request:Request,course:string,readOnly:boolean,current:()=>boolean,expectedIdentity?:string|null):Promise<NativePurchaseOutcome|null>{
 if(!bankUUID.test(course)||!current())return null;
 const coursePath="/v1/academy/courses/"+encodeURIComponent(course);
 const read=<T,>(fn:(signal:AbortSignal)=>Promise<T>)=>academyReadWithDeadline(fn,10000);
 const owner=await read(signal=>readNativeCoursePurchases(request,"",signal));
 if(expectedIdentity&&expectedIdentity!==owner.identity_id)throw new AcademyAccessError(403,"Сессия изменена.");
 const byCourse=async()=>{try{return requireBankStatus(await read(signal=>request(coursePath+"/checkout/status","GET",undefined,undefined,signal)),course);}
  catch(error){if(error instanceof AcademyAccessError&&error.status===404)return null;throw error;}};
 let status=await byCourse();
 if(!current())return null;
 const finish=async(redirect?:string)=>{
  const history=await read(signal=>readNativeCoursePurchases(request,"",signal));
  if(!current())return null;
  if(history.identity_id!==owner.identity_id)throw new AcademyAccessError(403,"Сессия изменена.");
  const exact=history.orders.find(row=>row.order_id===status?.order_id);
  return {history,status,...(redirect&&exact?.course_id===course&&exact.payment_state==="SENT"&&!exact.requires_reconciliation?{redirect}:{})};
 };
 if(readOnly||(status&&status.next_action!=="CONTINUE_CHECKOUT"))return finish();
 try{
  // Stable per-course key survives loss of all local storage. The server
  // separately serializes buyer/product and permits Init only for CREATED.
  const result=await academyReadWithDeadline(signal=>request(coursePath+"/checkout","POST",{},{"Idempotency-Key":"native-course-"+course,"X-Checkout-Identity":owner.identity_id},signal),15000) as BankRedirect;
  if(!result||!bankUUID.test(result.order_id)||result.state!=="SENT"||(status&&status.order_id!==result.order_id))throw new Error("Платёжная форма не подтверждена.");
  const redirect=bankPaymentURL(result.payment_url);
  status=requireBankStatus(await read(signal=>request("/v1/academy/bank/orders/"+encodeURIComponent(result.order_id),"GET",undefined,undefined,signal)),course,result.order_id);
  if(!current())return null;
  if(status.payment_state!=="SENT")return finish();
  return finish(redirect);
 }catch(error){
  if(!current())return null;
  if(academySessionRejected(error))throw error;
  // Ambiguous write result: one read-only recovery, never a repeated Init.
  status=await byCourse();
  if(!status)throw error;
  return finish();
 }
}
