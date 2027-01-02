import type {ReservationWithdrawal as GeneratedReservationWithdrawal} from "./generated/apgic-v1.ts";
export type ReservationWithdrawal=GeneratedReservationWithdrawal;
export type ReservationResponse={ok:boolean;status:number;value:unknown};
export type ReservationRequest=(path:string,init?:RequestInit)=>Promise<ReservationResponse>;
const uuid=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
export const reservationPath=(hold:string)=>{if(!uuid.test(hold))throw Error("RESERVATION_INVALID");return "/v1/client/reservations/"+hold+"/withdrawal"};
const states=["HELD","PENDING_PAYMENT","CONFIRMED","CANCELLED","EXPIRED","COMPLETED","NO_SHOW"];
const reasons=["NO_ORDER","TERMINAL","REVIEW_REQUIRED","NOT_ELIGIBLE","TIME_ELAPSED"];
export function requireReservation(value:unknown,hold?:string):ReservationWithdrawal{
 if(!value||typeof value!=="object")throw Error("RESERVATION_INVALID");
 const r=value as ReservationWithdrawal;
 if(typeof r.hold_id!=="string"||!uuid.test(r.hold_id)||typeof r.booking_id!=="string"||!uuid.test(r.booking_id)||(hold!==undefined&&r.hold_id!==hold)||typeof r.booking_materialized!=="boolean"||!states.includes(r.state)||typeof r.starts_at!=="string"||!Number.isFinite(Date.parse(r.starts_at))||typeof r.expires_at!=="string"||!Number.isFinite(Date.parse(r.expires_at))||typeof r.can_withdraw!=="boolean"||!reasons.includes(r.reason)||typeof r.revision!=="string"||! /^[0-9a-f]{64}$/.test(r.revision)||r.can_withdraw!==(r.reason==="NO_ORDER")||(r.can_withdraw&&!["HELD","PENDING_PAYMENT"].includes(r.state)))throw Error("RESERVATION_INVALID");
 return r;
}
function checked(response:ReservationResponse){if(!response.ok)throw Error(response.status===401||response.status===403||response.status===404?"RESERVATION_DENIED":response.status===409?"RESERVATION_CHANGED":"RESERVATION_UNAVAILABLE");return response.value;}
const continuation=/^([0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12})\.[0-9a-f]{64}$/;
export type ReservationPage={items:ReservationWithdrawal[];nextCursor:string;complete:boolean};
export async function readReservationPage(request:ReservationRequest,expectedIdentity?:string,after?:string):Promise<ReservationPage>{
 if(after!==undefined&&!continuation.test(after))throw Error("RESERVATION_INVALID");
 const v=checked(await request("/v1/client/reservations"+(after?"?after="+encodeURIComponent(after):""))) as {identity_id?:string;items?:unknown[];next_cursor?:unknown};
 if(!v||typeof v.identity_id!=="string"||!uuid.test(v.identity_id)||(expectedIdentity!==undefined&&v.identity_id!==expectedIdentity)||!Array.isArray(v.items)||v.items.length>50)throw Error("RESERVATION_INVALID");
 const rows=v.items.map(r=>requireReservation(r));
 if(new Set(rows.map(r=>r.hold_id)).size!==rows.length||after&&rows.some(r=>r.hold_id===after.split(".")[0]))throw Error("RESERVATION_INVALID");
 // Older servers omit next_cursor. A full legacy page cannot prove completeness.
 if(v.next_cursor===undefined){if(after)throw Error("RESERVATION_INVALID");return {items:rows,nextCursor:"",complete:rows.length<50}}
 if(typeof v.next_cursor!=="string"||v.next_cursor&&(rows.length!==50||!continuation.test(v.next_cursor)||v.next_cursor.split(".")[0]!==rows[49].hold_id||v.next_cursor===after))throw Error("RESERVATION_INVALID");
 return {items:rows,nextCursor:v.next_cursor,complete:!v.next_cursor};
}
export async function readReservations(request:ReservationRequest,hold?:string,expectedIdentity?:string):Promise<ReservationWithdrawal[]>{
 if(hold)return [requireReservation(checked(await request(reservationPath(hold))),hold)];
 return (await readReservationPage(request,expectedIdentity)).items;
}
// A withdrawal may have committed even when both transport responses are lost.
// Keep the original revision (and, when available, the POST's receipt) only
// in the current owner view. Rechecking an attempt is strictly GET-only.
export type ReservationWithdrawalAttempt={known:ReservationWithdrawal;observed?:ReservationWithdrawal};
export const withdrawalDefinitivelyRejected=(error:unknown)=>{
 const status=(error as {status?:number}|null)?.status;
 return typeof status==="number"&&status>=400&&status<500&&status!==408&&status!==429;
};
export async function beginReservationWithdrawal(request:ReservationRequest,known:ReservationWithdrawal,current:()=>boolean=()=>true):Promise<ReservationWithdrawalAttempt>{
 if(!known.can_withdraw||!current())throw Error("RESERVATION_CHANGED");
 const path=reservationPath(known.hold_id);
 let observed:ReservationWithdrawal|undefined;
 try{
  const response=await request(path,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({revision:known.revision})});
  if(!response.ok&&response.status>=400&&response.status<500&&response.status!==408&&response.status!==429)throw Object.assign(Error("RESERVATION_REJECTED"),{status:response.status});
  observed=requireReservation(checked(response),known.hold_id);
 }catch(error){
  if(!current())throw Error("RESERVATION_CONTEXT_CHANGED");
  if(withdrawalDefinitivelyRejected(error))throw error;
 }
 if(!current())throw Error("RESERVATION_CONTEXT_CHANGED");
 return {known,...(observed?{observed}:{})};
}
export async function confirmReservationWithdrawal(request:ReservationRequest,attempt:ReservationWithdrawalAttempt,current:()=>boolean=()=>true){
 const {known,observed}=attempt;
 if(!known.can_withdraw||!current())throw Error("RESERVATION_CONTEXT_CHANGED");
 // A generic terminal state cannot prove the action: expiry or another actor
 // may have changed it. Read the stored audit of this original revision.
 const path=reservationPath(known.hold_id);
 const verified=requireReservation(checked(await request(path+"?receipt_revision="+encodeURIComponent(known.revision))),known.hold_id);
 if(!current())throw Error("RESERVATION_CONTEXT_CHANGED");
 if(!["CANCELLED","EXPIRED"].includes(verified.state)||verified.booking_id!==known.booking_id||verified.booking_materialized!==known.booking_materialized||verified.revision===known.revision||verified.can_withdraw||verified.reason!=="TERMINAL"||observed&&(observed.state!==verified.state||observed.booking_id!==known.booking_id||observed.revision!==verified.revision||observed.can_withdraw))throw Error("RESERVATION_INVALID");
 return verified;
}
export async function withdrawReservation(request:ReservationRequest,known:ReservationWithdrawal,current:()=>boolean=()=>true){
 return confirmReservationWithdrawal(request,await beginReservationWithdrawal(request,known,current),current);
}
export function reservationLine(r:ReservationWithdrawal){
 if(r.state==="CANCELLED")return "Резерв снят. Этот раздел не подтверждает возврат.";
 if(r.state==="EXPIRED")return "Срок резерва истёк.";
 if(r.can_withdraw)return "Неоплаченный резерв можно снять без финансовой операции.";
 if(r.reason==="REVIEW_REQUIRED")return "Требуется проверка администратором. Отмена и возврат не подтверждены.";
 return "Самостоятельное снятие резерва сейчас недоступно.";
}
