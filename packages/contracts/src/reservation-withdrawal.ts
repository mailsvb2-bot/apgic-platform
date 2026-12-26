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
export async function readReservations(request:ReservationRequest,hold?:string,expectedIdentity?:string):Promise<ReservationWithdrawal[]>{
 if(hold)return [requireReservation(checked(await request(reservationPath(hold))),hold)];
 const v=checked(await request("/v1/client/reservations")) as {identity_id?:string;items?:unknown[]};
 if(!v||typeof v.identity_id!=="string"||!uuid.test(v.identity_id)||(expectedIdentity!==undefined&&v.identity_id!==expectedIdentity)||!Array.isArray(v.items)||v.items.length>50)throw Error("RESERVATION_INVALID");
 const rows=v.items.map(r=>requireReservation(r));
 if(new Set(rows.map(r=>r.hold_id)).size!==rows.length)throw Error("RESERVATION_INVALID");
 return rows;
}
export async function withdrawReservation(request:ReservationRequest,known:ReservationWithdrawal){
 if(!known.can_withdraw)throw Error("RESERVATION_CHANGED");
 const path=reservationPath(known.hold_id);
 const result=requireReservation(checked(await request(path,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({revision:known.revision})})),known.hold_id);
 const verified=requireReservation(checked(await request(path)),known.hold_id);
 if(!["CANCELLED","EXPIRED"].includes(result.state)||result.state!==verified.state||result.booking_id!==known.booking_id||verified.booking_id!==known.booking_id||verified.revision!==result.revision||verified.can_withdraw)throw Error("RESERVATION_INVALID");
 return verified;
}
export function reservationLine(r:ReservationWithdrawal){
 if(r.state==="CANCELLED")return "Резерв снят. Этот раздел не подтверждает возврат.";
 if(r.state==="EXPIRED")return "Срок резерва истёк.";
 if(r.can_withdraw)return "Неоплаченный резерв можно снять без финансовой операции.";
 if(r.reason==="REVIEW_REQUIRED")return "Требуется проверка администратором. Отмена и возврат не подтверждены.";
 return "Самостоятельное снятие резерва сейчас недоступно.";
}
