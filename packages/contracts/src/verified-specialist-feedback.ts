import type {VerifiedFeedbackView,VerifiedFeedbackReceipt} from "./generated/apgic-v1.ts";
import {parseClientPersonalView} from "./client-personal.ts";

const uuid=(value:unknown):value is string=>typeof value==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value);
const object=(value:unknown):value is Record<string,unknown>=>!!value&&typeof value==="object"&&!Array.isArray(value);
const exact=(value:Record<string,unknown>,required:string[],optional:string[]=[])=>required.every(key=>Object.hasOwn(value,key))&&Object.keys(value).every(key=>required.includes(key)||optional.includes(key));
export const verifiedFeedbackStates:Record<VerifiedFeedbackReceipt["state"],string>={
 PENDING:"Оценка зарегистрирована. Она появится в рейтинге только после независимой проверки.",
 APPROVED:"Оценка одобрена независимой проверкой.",
 REJECTED:"Оценка не одобрена независимой проверкой.",
 WITHDRAWN:"Ранее одобренная оценка отозвана независимой проверкой."
};
export const verifiedFeedbackPath=(bookingID:string)=>"/v1/client/bookings/"+encodeURIComponent(bookingID)+"/specialist-feedback";
export function parseVerifiedFeedback(value:unknown,identity:string,bookingID:string):VerifiedFeedbackView{
 const invalid=()=>{throw new Error("FEEDBACK_INVALID");};
 if(!object(value)||!exact(value,["identity_id","booking_id","eligible"],["feedback"])||!uuid(value.identity_id)||value.identity_id!==identity||!uuid(value.booking_id)||value.booking_id!==bookingID||typeof value.eligible!=="boolean")return invalid();
 if(value.feedback!==undefined){
  const f=value.feedback;
  if(value.eligible||!object(f)||!exact(f,["id","rating","state","submitted_at"])||!uuid(f.id)||typeof f.rating!=="number"||!Number.isInteger(f.rating)||f.rating<1||f.rating>5||typeof f.state!=="string"||!Object.hasOwn(verifiedFeedbackStates,f.state)||typeof f.submitted_at!=="string"||!Number.isFinite(Date.parse(f.submitted_at)))return invalid();
 }
 return value as unknown as VerifiedFeedbackView;
}
type Response={status:number;ok:boolean;value:unknown};
export type FeedbackRequest=(path:string,method:"GET"|"POST",identity?:string,body?:string)=>Promise<Response>;
const requireCurrent=(current:()=>boolean)=>{if(!current())throw new Error("FEEDBACK_CONTEXT_CHANGED");};
async function signedOwner(request:FeedbackRequest,current:()=>boolean){
 requireCurrent(current);const res=await request("/v1/client/personal","GET");requireCurrent(current);
 if(res.status===401||res.status===403)throw new Error("FEEDBACK_SESSION_LOST");
 if(!res.ok)throw new Error("FEEDBACK_UNAVAILABLE");
 return parseClientPersonalView(res.value).identity_id;
}
export async function readVerifiedFeedback(request:FeedbackRequest,bookingID:string,current:()=>boolean,expectedIdentity?:string):Promise<VerifiedFeedbackView>{
 if(!uuid(bookingID))throw new Error("FEEDBACK_INVALID");
 const owner=await signedOwner(request,current);
 if(expectedIdentity!==undefined&&owner!==expectedIdentity)throw new Error("FEEDBACK_SESSION_LOST");
 const res=await request(verifiedFeedbackPath(bookingID),"GET",owner);requireCurrent(current);
 if(res.status===401||res.status===403)throw new Error("FEEDBACK_SESSION_LOST");
 if(res.status===404)throw new Error("FEEDBACK_NOT_AVAILABLE");
 if(!res.ok)throw new Error("FEEDBACK_UNAVAILABLE");
 const result=parseVerifiedFeedback(res.value,owner,bookingID);
 if(await signedOwner(request,current)!==owner)throw new Error("FEEDBACK_SESSION_LOST");
 requireCurrent(current);return result;
}
// At most one explicit POST. Even a 201 is not displayed until an owner-scoped
// canonical GET confirms persisted rating/current moderation. A lost or 409
// response is resolved by reading, never an automatic retry of the write.
export async function submitVerifiedFeedback(request:FeedbackRequest,previous:VerifiedFeedbackView,rating:number,current:()=>boolean):Promise<VerifiedFeedbackView>{
 if(!previous.eligible||previous.feedback||!Number.isInteger(rating)||rating<1||rating>5)throw new Error("FEEDBACK_INVALID");
 const fresh=await readVerifiedFeedback(request,previous.booking_id,current,previous.identity_id);
 if(!fresh.eligible||fresh.feedback)return fresh;
 requireCurrent(current);
 try{
  const res=await request("/v1/specialist-feedback","POST",fresh.identity_id,JSON.stringify({booking_id:fresh.booking_id,rating}));
  requireCurrent(current);
  if(res.status===401||res.status===403)throw new Error("FEEDBACK_SESSION_LOST");
 }catch(cause){
  requireCurrent(current);
  if(cause instanceof Error&&cause.message==="FEEDBACK_SESSION_LOST")throw cause;
 }
 const result=await readVerifiedFeedback(request,previous.booking_id,current,previous.identity_id);
 if(!result.feedback)throw new Error("FEEDBACK_UNCONFIRMED");
 return result;
}
