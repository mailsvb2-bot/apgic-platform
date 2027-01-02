import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {parseRescheduleRequest,parseRescheduleSnapshot,requireAnchoredProposalReceipt,recoverAnchoredProposal,requireRescheduleDecisionReceipt,type RelativeRescheduleDraft,type RescheduleRequest} from "../../../packages/contracts/src/booking-reschedule-request.ts";
export const validRescheduleUUID=(value:unknown):value is string=>typeof value==="string"&&/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(value);
export type RescheduleSession={baseURL:string;sessionCookie?:string};
export async function rescheduleJSON(s:RescheduleSession,path:string,init:RequestInit,current:()=>boolean,send:typeof fetch=fetch):Promise<unknown>{
 const base=new URL(s.baseURL);
 if(base.origin!==canonicalAPGICOrigin&&!/^http:\/\/127\.0\.0\.1(?::\d+)?$/.test(base.origin))throw new Error("RESCHEDULE_ORIGIN_INVALID");
 const url=new URL(path,base.origin);
 if(url.origin!==base.origin||!(/^\/v1\/bookings\/[0-9a-f-]+\/reschedule-requests(?:\/key|\/[0-9a-f-]+\/decision)?$/i.test(url.pathname)||url.pathname==="/v1/specialist/workspace"))throw new Error("RESCHEDULE_PATH_INVALID");
 if(!current())throw new Error("RESCHEDULE_CONTEXT_CHANGED");
 const headers=new Headers(init.headers);headers.set("Accept","application/json");
 if(s.sessionCookie)headers.set("Cookie",s.sessionCookie);
 const res=await send(url.toString(),{...init,headers,credentials:"include",cache:"no-store"});
 if(!current())throw new Error("RESCHEDULE_CONTEXT_CHANGED");
 if(res.status===401||res.status===403)throw new Error("RESCHEDULE_SESSION_LOST");
 if(res.status===404)throw new Error("RESCHEDULE_BOOKING_UNAVAILABLE");
 if(!res.ok)throw Object.assign(new Error(res.status===409?"Время недоступно или запись уже изменилась.":"Не удалось выполнить действие."),{status:res.status});
 const value=await res.json();if(!current())throw new Error("RESCHEDULE_CONTEXT_CHANGED");return value;
}
export function reschedulePath(bookingID:string){
 if(!validRescheduleUUID(bookingID))throw new Error("RESCHEDULE_BOOKING_INVALID");
 return "/v1/bookings/"+bookingID+"/reschedule-requests";
}
export async function readReschedules(s:RescheduleSession,id:string,current:()=>boolean,send:typeof fetch=fetch,receiptID?:string,signal?:AbortSignal){
 if(receiptID!==undefined&&!validRescheduleUUID(receiptID))throw new Error("RESCHEDULE_KEY_INVALID");
 const path=reschedulePath(id)+(receiptID?"?receipt_id="+encodeURIComponent(receiptID):"");
 return parseRescheduleSnapshot(await rescheduleJSON(s,path,{signal},current,send),id);
}
export async function rescheduleKey(s:RescheduleSession,id:string,current:()=>boolean,send:typeof fetch=fetch){
 const result=await rescheduleJSON(s,reschedulePath(id)+"/key",{},current,send) as {request_key?:unknown};
 if(!validRescheduleUUID(result?.request_key))throw new Error("RESCHEDULE_KEY_INVALID");
 return result.request_key;
}
export async function proposeReschedule(s:RescheduleSession,id:string,key:string,draft:RelativeRescheduleDraft,current:()=>boolean,send:typeof fetch=fetch){
 if(!validRescheduleUUID(key))throw new Error("RESCHEDULE_KEY_INVALID");
 if(!draft?.expected_original_start||!draft.expected_original_end||!draft.proposed_start)throw new Error("RESCHEDULE_EXPECTATION_REQUIRED");
 try{
  const result=parseRescheduleRequest(await rescheduleJSON(s,reschedulePath(id),{method:"POST",headers:{"Content-Type":"application/json","Idempotency-Key":key},body:JSON.stringify(draft)},current,send),id);
  requireAnchoredProposalReceipt(result,draft,key);return result;
 }catch(error){
  if(!current())throw error;
  const status=(error as {status?:number})?.status;
  if((status!==undefined&&status>=400&&status<500)||(error instanceof Error&&/^RESCHEDULE_(SESSION_LOST|BOOKING_UNAVAILABLE|CONTEXT_CHANGED|ORIGIN_INVALID|PATH_INVALID|BOOKING_INVALID)$/.test(error.message)))throw error;
  const snapshot=await readReschedules(s,id,current,send,key);
  return recoverAnchoredProposal(snapshot,draft,key);
 }
}
export async function decideReschedule(s:RescheduleSession,id:string,row:RescheduleRequest,decision:"ACCEPTED"|"DECLINED"|"CANCELLED",current:()=>boolean,send:typeof fetch=fetch){
 if(!validRescheduleUUID(row.id)||row.booking_id!==id||row.state!=="PENDING"||(decision==="CANCELLED")!==row.mine)throw new Error("RESCHEDULE_DECISION_INVALID");
 const result=parseRescheduleRequest(await rescheduleJSON(s,reschedulePath(id)+"/"+row.id+"/decision",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({decision})},current,send),id);
 requireRescheduleDecisionReceipt(result,row,decision);return result;
}
