import {academyAppealWorkIsValid,academyAppealReceiptMatches,academyAppealDefinitiveRejection,type AcademyAppealDecision,type AcademyAppealReviewWork} from "./academy-access.ts";

export type ConfirmedAppealRequest=(path:string,body:unknown|undefined,owner:string|undefined)=>Promise<unknown>;
export type ConfirmedAppealCommand={owner:string;decision:AcademyAppealDecision};
const uuid=(value:unknown):value is string=>typeof value==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value);
export const confirmedAcademyAppealQueue="/v1/academy/review/appeals/confirmed-owner";
export const confirmedAcademyAppealPath=(id:string)=>"/v1/academy/review/appeals/"+encodeURIComponent(id)+"/confirmed-owner";
const denied=()=>Object.assign(Error("ACADEMY_APPEAL_OWNER_CHANGED"),{status:403});
export async function readConfirmedAcademyAppealQueue(send:ConfirmedAppealRequest,expected?:string){
 const v=await send(confirmedAcademyAppealQueue,undefined,expected) as {identity_id?:string;appeals?:AcademyAppealReviewWork[]}|null;
 if(!v||!uuid(v.identity_id)||(expected&&v.identity_id!==expected))throw denied();
 if(!Array.isArray(v.appeals)||v.appeals.length>100||v.appeals.some(x=>!academyAppealWorkIsValid(x)||!uuid(x.id)||!uuid(x.attempt_id))||
 new Set(v.appeals.map(x=>x.id)).size!==v.appeals.length)throw Error("ACADEMY_INVALID_APPEAL_QUEUE");
 return {identity:v.identity_id,appeals:v.appeals};
}
function requireReceipt(value:unknown,command:ConfirmedAppealCommand){
 const v=value as {identity_id?:string;receipt?:unknown}|null;
 if(!v||v.identity_id!==command.owner)throw denied();
 if(!academyAppealReceiptMatches(command.decision,v.receipt))throw Error("ACADEMY_UNCONFIRMED_APPEAL_RECEIPT");
 return v.receipt;
}
export async function readConfirmedAcademyAppealReceipt(send:ConfirmedAppealRequest,command:ConfirmedAppealCommand){
 const {decision,owner}=command;
 if(!uuid(owner)||!uuid(decision.id)||!uuid(decision.attempt_id))throw denied();
 return requireReceipt(await send(confirmedAcademyAppealPath(decision.id),undefined,owner),command);
}
// One write only; a readback after either a positive or ambiguous response is
// the exact current owner boundary. Explicit rejection never becomes success.
export async function submitConfirmedAcademyAppeal(send:ConfirmedAppealRequest,command:ConfirmedAppealCommand){
 const {decision,owner}=command;
 if(!uuid(owner)||!uuid(decision.id)||!uuid(decision.attempt_id))throw denied();
 try{
  const result=await send(confirmedAcademyAppealPath(decision.id),{attempt_id:decision.attempt_id,...decision.input},owner);
  requireReceipt(result,command);
 }catch(cause){if(academyAppealDefinitiveRejection(cause))throw cause;}
 return readConfirmedAcademyAppealReceipt(send,command);
}
