import type { ConsultationJoinGrant, ConsultationReadySnapshot } from './generated/apgic-v1';

const bookingIDPattern = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const bookingStates = new Set(['HELD','PENDING_PAYMENT','CONFIRMED','CANCELLED','EXPIRED','COMPLETED','NO_SHOW']);
const consultationStates = new Set(['SCHEDULED','READY','IN_PROGRESS','RECOVERING','TECHNICAL_FAILURE','COMPLETED']);
const timestamp = (value: unknown): value is string => typeof value === 'string' && Number.isFinite(Date.parse(value));

/** Bound a consultation request including its response body. The deadline
 * rejects even if a native transport does not honor cancellation. It does
 * not authorize a retry or treat a timed-out mutation as failed. */
async function boundedConsultationOperation<T>(request:(signal:AbortSignal)=>Promise<T>):Promise<T>{
  const controller=new AbortController();
  let timer:ReturnType<typeof setTimeout>|undefined;
  try{
    return await Promise.race([
      request(controller.signal),
      new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("CONSULT_EVIDENCE_TIMEOUT"));},8000);}),
    ]);
  }finally{if(timer!==undefined)clearTimeout(timer);}
}
export async function readBoundedConsultationEvidence<T>(
  bookingID:string, request:(signal:AbortSignal)=>Promise<{status:number;json():Promise<unknown>}>,
  requireValue:(value:unknown,bookingID:string)=>T,
):Promise<T>{
  if(!validConsultationBookingID(bookingID))throw Error("CONSULT_BOOKING_ID_INVALID");
  return boundedConsultationOperation(async signal=>{
    const response=await request(signal);
    if(response.status===401||response.status===403)throw Error("CONSULT_SESSION_REQUIRED");
    if(response.status===404)throw Error("CONSULT_NOT_FOUND");
    if(response.status<200||response.status>=300)throw Error("CONSULT_UNAVAILABLE");
    return requireValue(await response.json(),bookingID);
  });
}
export function validConsultationBookingID(value: string): boolean { return bookingIDPattern.test(value); }
export function requireConsultationReadiness(data: unknown, id: string): ConsultationReadySnapshot {
  const r = data as Partial<ConsultationReadySnapshot> | null;
  if (!r || r.booking_id !== id || !validConsultationBookingID(id) ||
      (r.role !== 'CLIENT' && r.role !== 'SPECIALIST') || !bookingStates.has(r.booking_state ?? '') ||
      !timestamp(r.opens_at) || !timestamp(r.closes_at) || Date.parse(r.opens_at) >= Date.parse(r.closes_at) ||
      (r.consultation_state !== undefined && !consultationStates.has(r.consultation_state)) ||
      (r.client_ready_at !== undefined && !timestamp(r.client_ready_at)) ||
      (r.specialist_ready_at !== undefined && !timestamp(r.specialist_ready_at))) throw new Error('CONSULT_READINESS_INVALID');
  return r as ConsultationReadySnapshot;
}
export function consultationMayRequestRoom(r: ConsultationReadySnapshot | null): boolean {
  return Boolean(r && r.booking_state === 'CONFIRMED' && r.client_ready_at && r.specialist_ready_at &&
    r.consultation_state !== 'COMPLETED' && r.consultation_state !== 'TECHNICAL_FAILURE');
}
export function consultationOwnReadinessConfirmed(r: ConsultationReadySnapshot, role: ConsultationReadySnapshot['role']): boolean {
  return r.role === role && r.booking_state === 'CONFIRMED' && r.consultation_state !== 'COMPLETED' &&
    r.consultation_state !== 'TECHNICAL_FAILURE' && Boolean(role === 'CLIENT' ? r.client_ready_at : r.specialist_ready_at);
}
export function consultationReadinessMessage(r: ConsultationReadySnapshot): string {
  return consultationMayRequestRoom(r) ? 'Готовность обеих сторон подтверждена сервером. Можно запросить вход в комнату.' : 'Ваша готовность подтверждена сервером.';
}
export function consultationReadinessReplyAmbiguous(error: unknown): boolean {
  return error instanceof TypeError || error instanceof SyntaxError ||
    error instanceof Error && ['CONSULT_UNAVAILABLE','CONSULT_READINESS_INVALID'].includes(error.message);
}
export async function confirmConsultationReadinessWithReadback(id: string, role: ConsultationReadySnapshot['role'], current: () => boolean,
  write: () => Promise<unknown>, read: () => Promise<unknown>, onAmbiguous: () => void = () => {}): Promise<ConsultationReadySnapshot|null> {
  if (!current()) return null;
  let payload: ConsultationReadySnapshot;
  try { payload = requireConsultationReadiness(await write(), id); }
  catch (error) {
    if (!current()) return null;
    if (!consultationReadinessReplyAmbiguous(error)) throw error;
    onAmbiguous();
    payload = requireConsultationReadiness(await read(), id);
  }
  if (!current()) return null;
  if (!consultationOwnReadinessConfirmed(payload, role)) throw new Error('CONSULT_READINESS_UNCONFIRMED');
  return payload;
}
export function requireConsultationRoomGrant(data: unknown, id: string, now = Date.now()): ConsultationJoinGrant {
  const g = data as Partial<ConsultationJoinGrant> | null;
  if (!g || g.booking_id !== id || g.credential_scope !== 'ROOM_JOIN' ||
      typeof g.provider_instance_id !== 'string' || !g.provider_instance_id ||
      typeof g.join_uri !== 'string' || !g.join_uri.startsWith('https://') ||
      !timestamp(g.credential_expires_at) || Date.parse(g.credential_expires_at) <= now ||
      g.reason_code !== 'COMM_JOIN_ALLOWED') throw new Error('COMM_JOIN_GRANT_INVALID');
  const uri = new URL(g.join_uri);
  if (uri.protocol !== 'https:' || uri.username || uri.password || !uri.hostname) throw new Error('COMM_JOIN_GRANT_INVALID');
  return g as ConsultationJoinGrant;
}

/** Only the canonical explicit denial makes this attempt's public key
 * unusable. A timeout, 503 or unrecognized reply is ambiguous; retain the
 * key to recover the same grant without creating another provider room. */
export async function consultationJoinAuthorityChanged(response:{status:number;json():Promise<unknown>}):Promise<boolean>{
  if(response.status!==403)return false;
  try {
    const body=await response.json() as {code?:unknown}|null;
    return body?.code==="COMM_JOIN_AUTHORITY_CHANGED";
  }catch{return false;}
}
export function consultationJoinMustRenewKey(error:unknown):boolean{
  return error instanceof Error&&error.message==="COMM_JOIN_AUTHORITY_CHANGED";
}

/** A late response from an earlier screen, account, booking, or denied read
 * cannot open a provider credential. This is UI lifetime protection only;
 * the server remains the sole owner of participant and entitlement checks. */
export function createConsultationViewAuthority() {
  let revision = 0;
  return { invalidate: () => { revision++; }, capture: () => { const current = revision; return () => revision === current; } };
}

/** Private, bounded client self-report after the canonical provider completion. */
export type ConsultationOutcomeDraft = Pick<import('./generated/apgic-v1').ConsultationClientOutcomeRequest,'progress'|'match_satisfaction'|'idempotency_key'>;
export type ConsultationOutcome = import('./generated/apgic-v1').ConsultationClientOutcome;
export type ProviderConsultationResult = import('./generated/apgic-v1').ConsultationResult;

export function requireProviderConsultationResult(data:unknown,id:string):ProviderConsultationResult {
  const r=data as Partial<ProviderConsultationResult>|null;
  if(!r||r.booking_id!==id||!validConsultationBookingID(id)||!consultationStates.has(r.state??'')||
    typeof r.provider_instance_id!=='string'||!r.provider_instance_id.trim()||
    (r.completion_evidence_ref!==undefined&&typeof r.completion_evidence_ref!=='string')||
    (r.state==='COMPLETED'&&(typeof r.completion_evidence_ref!=='string'||!r.completion_evidence_ref.trim())))throw new Error('CONSULT_RESULT_INVALID');
  return r as ProviderConsultationResult;
}
export function consultationMayReportOutcome(ready:ConsultationReadySnapshot|null,result:ProviderConsultationResult|null,id:string):boolean {
  return Boolean(ready?.booking_id===id&&ready.role==='CLIENT'&&['CONFIRMED','COMPLETED'].includes(ready.booking_state)&&
    (!ready.consultation_state||ready.consultation_state==='COMPLETED')&&result?.booking_id===id&&result.state==='COMPLETED'&&result.completion_evidence_ref?.trim());
}
export function requireConsultationOutcome(data:unknown,id:string,expected?:Pick<ConsultationOutcomeDraft,'progress'|'match_satisfaction'>):ConsultationOutcome {
  const r=data as Partial<ConsultationOutcome>|null;
  if(!r||r.booking_id!==id||!validConsultationBookingID(id)||!Number.isInteger(r.progress)||r.progress! < -2||r.progress! > 2||
    !Number.isInteger(r.match_satisfaction)||r.match_satisfaction! < 1||r.match_satisfaction! > 5||!timestamp(r.reported_at)||typeof r.idempotent!=='boolean'||
    (expected&&(r.progress!==expected.progress||r.match_satisfaction!==expected.match_satisfaction)))throw new Error('CONSULT_OUTCOME_INVALID');
  return r as ConsultationOutcome;
}
/** The existing outcome read can legitimately return 404 before the first
 * report. Bound the response without turning unavailable into an empty result. */
export async function readBoundedConsultationOutcome(id:string,request:(signal:AbortSignal)=>Promise<{status:number;json():Promise<unknown>}>):Promise<ConsultationOutcome|null>{
  if(!validConsultationBookingID(id))throw Error("CONSULT_BOOKING_ID_INVALID");
  return boundedConsultationOperation(async signal=>{
    const response=await request(signal);
    if(response.status===404)return null;
    if(response.status===401||response.status===403)throw Error("CONSULT_SESSION_REQUIRED");
    if(response.status<200||response.status>=300)throw Error("CONSULT_UNAVAILABLE");
    return requireConsultationOutcome(await response.json(),id);
  });
}
/** An explicit new report is anchored to the last observed server record.
 * Same booking + prior report + chosen values replays even across a lost
 * acknowledgement/restart; a later intentional report has a new anchor.
 * Never persist private feedback in browser/mobile storage. */
export function prepareConsultationOutcome(id:string,progress:number,satisfaction:number,previous:ConsultationOutcome|null):ConsultationOutcomeDraft {
  if(!validConsultationBookingID(id)||!Number.isInteger(progress)||progress < -2||progress > 2||!Number.isInteger(satisfaction)||satisfaction < 1||satisfaction > 5)throw new Error('CONSULT_OUTCOME_INVALID');
  const anchor=previous?Date.parse(requireConsultationOutcome(previous,id).reported_at):'initial';
  return {progress,match_satisfaction:satisfaction,idempotency_key:`client-feedback:v1:${id}:${anchor}:${progress}:${satisfaction}`};
}
export async function submitVerifiedConsultationOutcome(id:string,draft:ConsultationOutcomeDraft,current:()=>boolean,
  readReady:(signal:AbortSignal)=>Promise<ConsultationReadySnapshot>,readResult:(signal:AbortSignal)=>Promise<ProviderConsultationResult>,write:(draft:ConsultationOutcomeDraft,signal:AbortSignal)=>Promise<unknown>):Promise<ConsultationOutcome|null>{
  if(!current())return null;
  if(!validConsultationBookingID(id)||!Number.isInteger(draft.progress)||draft.progress < -2||draft.progress > 2||
    !Number.isInteger(draft.match_satisfaction)||draft.match_satisfaction < 1||draft.match_satisfaction > 5||
    typeof draft.idempotency_key!=="string"||draft.idempotency_key.length<16||draft.idempotency_key.length>128||/\s/.test(draft.idempotency_key))throw new Error('CONSULT_OUTCOME_INVALID');
  const ready=requireConsultationReadiness(await boundedConsultationOperation(readReady),id);if(!current())return null;
  const result=requireProviderConsultationResult(await boundedConsultationOperation(readResult),id);if(!current())return null;
  if(!consultationMayReportOutcome(ready,result,id))throw new Error('CONSULT_ACCESS_CHANGED');
  const receipt=requireConsultationOutcome(await boundedConsultationOperation(signal=>write(draft,signal)),id,draft);
  return current()?receipt:null;
}
