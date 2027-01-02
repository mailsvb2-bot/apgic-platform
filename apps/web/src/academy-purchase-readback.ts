import {bankUUID,bankOrderDetailPath,requireBankStatus,reconcileBankOrderReadback,requireBankHistory,type BankStatus,type BankHistory} from "../../../packages/contracts/src/academy-bank-purchase.ts";

export async function readBankHistory(cursor="",signal?:AbortSignal,identity?:string):Promise<BankHistory>{
 const response=await fetch("/v1/academy/bank/orders"+(cursor?`?cursor=${encodeURIComponent(cursor)}`:""),{cache:"no-store",credentials:"same-origin",headers:identity?{"X-Checkout-Identity":identity}:undefined,signal:signal??AbortSignal.timeout(10000)}).catch(cause=>{throw Object.assign(new Error("История покупок недоступна.",{cause}),{transportUnavailable:true});});
 const data=await response.json().catch(()=>({}));
 if(!response.ok)throw Object.assign(new Error(data.message_safe||"История покупок недоступна."),{status:response.status});
 return requireBankHistory(data);
}
// A signed exact order read is independent of the paginated history.
async function readBankOrderExact(order:string,identity:string,signal:AbortSignal,course?:string):Promise<BankStatus>{
 if(!bankUUID.test(identity))throw new Error("Сессия не подтверждена.");
 const response=await fetch(bankOrderDetailPath(order),{cache:"no-store",credentials:"same-origin",redirect:"error",headers:{"X-Checkout-Identity":identity},signal});
 const payload=await response.json().catch(()=>({}));
 if(!response.ok)throw Object.assign(new Error("Исходная покупка недоступна."),{status:response.status});
 return requireBankStatus(payload,course,order);
}
async function readBankOrderHistoryProjection(order:string,identity:string,signal:AbortSignal,allowUnavailable:boolean):Promise<BankStatus|undefined>{
 try{
  const result=await readBankHistory("",signal,identity);
  if(result.identity_id!==identity)throw Object.assign(new Error("Сессия изменена."),{status:403});
  return result.orders.find(row=>row.order_id===order);
 }catch(cause){
  const status=(cause as {status?:number})?.status??0;
  // The exact signed endpoint remains authoritative for a historical detail
  // if only list transport is unavailable. Denied/malformed identity or an
  // aborted session is never treated as that independent outage.
  if(allowUnavailable&&!signal.aborted&&(status>=500&&status<600||(cause as {transportUnavailable?:boolean})?.transportUnavailable===true))return undefined;
  throw cause;
 }
}
export async function readBankOrderDetail(order:string,identity:string,signal=AbortSignal.timeout(10000),course?:string,allowHistoryUnavailable=false):Promise<BankStatus>{
 if(!bankUUID.test(identity))throw new Error("Сессия не подтверждена.");
 const before=allowHistoryUnavailable?undefined:await readBankOrderHistoryProjection(order,identity,signal,false);
 const detail=await readBankOrderExact(order,identity,signal,course);
 const after=await readBankOrderHistoryProjection(order,identity,signal,allowHistoryUnavailable);
 const latest=after??before;
 return latest?reconcileBankOrderReadback(detail,latest):detail;
}
