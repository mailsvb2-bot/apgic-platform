import {readPersonalBookingScope,readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";
import {requireSpecialistFinanceHistory,specialistFinanceHistoryPath,specialistFinancePageSize} from "../../../packages/contracts/src/specialist-finance-history.ts";
import type {SpecialistFinanceHistory} from "../../../packages/contracts/src/generated/apgic-v1.ts";

export async function readNativeSpecialistFinanceHistory(session:PersonalSession,identity:string,after:string,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000):Promise<SpecialistFinanceHistory>{
 const path=specialistFinanceHistoryPath(after);
 const owner=async()=>{
  if(!current())throw new Error("PERSONAL_SESSION_CHANGED");
  const scope=await readPersonalBookingScope(session,current,send,timeoutMS);
  if(scope.identity_id!==identity||!current())throw new Error("PERSONAL_SESSION_CHANGED");
 };
 await owner();
 const controller=new AbortController();
 let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  const read=async()=>{
   const response=await readPersonalSessionJSON(session,path,{method:"GET",signal:controller.signal},current,send);
   if(response.status===401||response.status===403)throw new Error("PERSONAL_SCOPE_SESSION_LOST");
   if(response.status===404)throw new Error("FINANCE_HISTORY_CURSOR_CHANGED");
   if(!response.ok)throw new Error("FINANCE_HISTORY_UNAVAILABLE");
   return requireSpecialistFinanceHistory(response.value,specialistFinancePageSize,identity);
  };
  const page=await Promise.race([read(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("FINANCE_HISTORY_TIMEOUT"));},timeoutMS);})]);
  await owner();
  return page;
 }finally{if(timer!==undefined)clearTimeout(timer);}
}
