// R3 shared server business truth, never local proof of provider attendance.
import type { BookingClientConfig } from "./mobile-booking-client.ts";
import {readBoundedConsultationEvidence,readBoundedConsultationOutcome,requireConsultationReadiness,requireConsultationRoomGrant,consultationJoinAuthorityChanged,consultationMayRequestRoom,requireProviderConsultationResult,requireConsultationOutcome, type ProviderConsultationResult, type ConsultationOutcome} from "../../../packages/contracts/src/consultation-access.ts";
import {requireConsultationTimeline} from "../../../packages/contracts/src/consultation-timeline.ts";
import type { ConsultationTimeline, ConsultationReadySnapshot } from "../../../packages/contracts/src/generated/apgic-v1";

export type ConsultationClientConfig=BookingClientConfig&{expectedIdentity?:string};
export type ConsultationReadiness = ConsultationReadySnapshot;
export type ConsultationResult = ProviderConsultationResult;
export type ClientOutcome = ConsultationOutcome;
type Transport = (url: string, init: {
  method: string; credentials: "include"; cache: "no-store"; headers: Record<string,string>; body?: string; signal?:AbortSignal; redirect?:"error";
}) => Promise<{ status: number; json(): Promise<unknown> }>;

function expectedParticipant(config:ConsultationClientConfig):Record<string,string>{
 if(config.expectedIdentity===undefined)return {};
 if(!/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(config.expectedIdentity))throw Error("CONSULT_PARTICIPANT_INVALID");
 return {"X-Consultation-Participant-Identity":config.expectedIdentity};
}
function endpoint(config: ConsultationClientConfig, bookingID: string, endpointName: "ready" | "result" | "outcome" | "timeline"): string {
  if (!/^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$/.test(bookingID)) {
    throw new Error("CONSULT_BOOKING_ID_INVALID");
  }
  let url: URL;
  try { url = new URL(config.baseURL); } catch { throw new Error("CONSULT_ORIGIN_INVALID"); }
  const loopback = url.protocol === "http:" && (url.hostname === "localhost" || url.hostname === "127.0.0.1");
  if ((url.protocol !== "https:" && !loopback) || url.username || url.password ||
      url.search || url.hash || (url.pathname !== "/" && url.pathname !== "")) {
    throw new Error("CONSULT_ORIGIN_INVALID");
  }
  return url.origin + "/v1/consultations/" + bookingID + "/" + endpointName;
}
function readOrThrow(status: number) {
  if (status === 401 || status === 403) throw new Error("CONSULT_SESSION_REQUIRED");
  if (status === 404) throw new Error("CONSULT_NOT_FOUND");
  if (status < 200 || status >= 300) throw new Error("CONSULT_UNAVAILABLE");
}
function transportDefault(url: string, init: Parameters<Transport>[1]) {
  return fetch(url, init);
}
function sendConsultationRequest(config:ConsultationClientConfig,bookingID:string,
  segment:"ready"|"result"|"outcome"|"timeline",method:"GET"|"POST",
  request:Transport=transportDefault,body?:string,signal?:AbortSignal){
  return request(endpoint(config,bookingID,segment),{
    method, credentials: "include", cache: "no-store",
    headers: { Accept: "application/json", ...expectedParticipant(config),
      ...(config.sessionCookie ? { Cookie: config.sessionCookie } : {}),
      ...(method === "POST" ? { "X-APGIC-Request": "consultation-v1" } : {}),
      ...(body ? { "Content-Type": "application/json" } : {}) },
    ...(body ? {body} : {}),...(signal?{signal,redirect:"error" as const}:{}),
  });
}
async function execute(config: ConsultationClientConfig, bookingID: string,
  segment: "ready" | "result" | "outcome" | "timeline", method: "GET" | "POST",
  request: Transport = transportDefault, body?: string,signal?:AbortSignal): Promise<unknown> {
  const response=await sendConsultationRequest(config,bookingID,segment,method,request,body,signal);
  if(segment==="ready" && method==="POST" && response.status===409) throw Error("CONSULT_READY_WINDOW_CLOSED");
  if(segment==="ready" && method==="POST" && response.status>=400 && response.status<500 && ![401,403,404].includes(response.status)) throw Error("CONSULT_READINESS_UNCONFIRMED");
  readOrThrow(response.status);
  return response.json();
}
export async function readConsultationReadiness(config: ConsultationClientConfig, bookingID: string,
  request?: Transport,signal?:AbortSignal): Promise<ConsultationReadiness> {
  if(signal)return requireConsultationReadiness(await execute(config,bookingID,"ready","GET",request,undefined,signal),bookingID);
  return readBoundedConsultationEvidence(bookingID,s=>sendConsultationRequest(config,bookingID,"ready","GET",request,undefined,s),requireConsultationReadiness);
}
export async function confirmConsultationReadiness(config: ConsultationClientConfig, bookingID: string,
  request?: Transport): Promise<ConsultationReadiness> {
  const v = await execute(config, bookingID, "ready", "POST", request);
  return requireConsultationReadiness(v, bookingID);
}
export async function readProviderConsultationResult(config: ConsultationClientConfig, bookingID: string,
  request?: Transport,signal?:AbortSignal): Promise<ConsultationResult> {
  if(signal)return requireProviderConsultationResult(await execute(config,bookingID,"result","GET",request,undefined,signal),bookingID);
  return readBoundedConsultationEvidence(bookingID,s=>sendConsultationRequest(config,bookingID,"result","GET",request,undefined,s),requireProviderConsultationResult);
}
export async function readConsultationTimeline(config:ConsultationClientConfig,bookingID:string,
  request:Transport=transportDefault):Promise<ConsultationTimeline> {
  const url=endpoint(config,bookingID,"timeline");
  return readBoundedConsultationEvidence(bookingID,signal=>request(url,{
    method:"GET",credentials:"include",cache:"no-store",redirect:"error",signal,
    headers:{Accept:"application/json",...expectedParticipant(config),...(config.sessionCookie?{Cookie:config.sessionCookie}:{})},
  }),requireConsultationTimeline);
}
export async function readClientOutcome(config:ConsultationClientConfig,bookingID:string,request:Transport=transportDefault):Promise<ClientOutcome|null>{
  return readBoundedConsultationOutcome(bookingID,signal=>request(endpoint(config,bookingID,"outcome"),{method:"GET",credentials:"include",cache:"no-store",redirect:"error",signal,headers:{Accept:"application/json",...expectedParticipant(config),...(config.sessionCookie?{Cookie:config.sessionCookie}:{})}}));
}
export async function recordClientOutcome(config: ConsultationClientConfig, bookingID: string, progress: number,
  satisfaction: number, idempotencyKey: string, request?: Transport,signal?:AbortSignal): Promise<ClientOutcome> {
  if (!Number.isInteger(progress) || progress < -2 || progress > 2 ||
      !Number.isInteger(satisfaction) || satisfaction < 1 || satisfaction > 5 ||
      idempotencyKey.length < 16 || idempotencyKey.length > 128) throw new Error("CONSULT_OUTCOME_INVALID");
  const v = await execute(config,bookingID,"outcome","POST",request,
    JSON.stringify({progress,match_satisfaction:satisfaction,idempotency_key:idempotencyKey}),signal);
  return requireConsultationOutcome(v,bookingID,{progress,match_satisfaction:satisfaction});
}

export type CommunicationJoinGrant = {
  booking_id: string; provider_instance_id: string; join_uri: string;
  credential_scope: "ROOM_JOIN"; credential_expires_at: string; reason_code: string;
};
export async function requestConsultationJoin(config: ConsultationClientConfig, bookingID: string,
  idempotencyKey: string, request: Transport = transportDefault): Promise<CommunicationJoinGrant> {
  if (idempotencyKey.length < 16 || idempotencyKey.length > 128 || /\s/.test(idempotencyKey)) {
    throw new Error("COMM_JOIN_KEY_INVALID");
  }
  const url = endpoint(config, bookingID, "ready").replace(/ready$/, "join");
  const response = await request(url, {
    method: "POST", credentials: "include", cache: "no-store",
    headers: {Accept:"application/json", ...expectedParticipant(config), "X-APGIC-Request":"consultation-v1",
      "Idempotency-Key":idempotencyKey,
      ...(config.sessionCookie ? {Cookie:config.sessionCookie} : {})},
  });
  if(await consultationJoinAuthorityChanged(response))throw Error("COMM_JOIN_AUTHORITY_CHANGED");
  readOrThrow(response.status);
  const v: unknown = await response.json();
  return requireConsultationRoomGrant(v, bookingID);
}

/** Execute the native handoff inside the current screen/identity lifetime.
 * It returns the confirmed readiness only after the external handoff; the
 * provider remains responsible for actual attendance and completion. */
export async function openNativeConsultationRoom(config: ConsultationClientConfig, bookingID: string,
  role: ConsultationReadiness["role"], key:string,current:()=>boolean,
  open:(uri:string)=>Promise<unknown>, issued:()=>void,request?:Transport):Promise<ConsultationReadiness|null>{
  if(!current())return null;
  const fresh=await readConsultationReadiness(config,bookingID,request);
  if(!current())return null;
  if(!consultationMayRequestRoom(fresh)||fresh.role!==role)throw new Error("CONSULT_ACCESS_CHANGED");
  const grant=await requestConsultationJoin(config,bookingID,key,request);
  if(!current())return null;
  issued();
  await open(requireConsultationRoomGrant(grant,bookingID).join_uri);
  return current()?fresh:null;
}

/** A single read lane for the visible consultation. Foreground changes fence
 * old readbacks, but do not invalidate an admitted mutation or its retry key.
 * Existing bounded transport reads finish before the coalesced next read. */
export function createNativeConsultationReadOwner(options:{foreground:boolean;mutationBusy:()=>boolean;read:(current:()=>boolean)=>Promise<void>;stale:()=>void}){
 let foreground=options.foreground,disposed=false,reading=false,pending=false,revision=0;
 function run(){
  if(disposed||!foreground||reading||!pending||options.mutationBusy())return;
  pending=false;reading=true;const observed=revision;
  const current=()=>!disposed&&foreground&&revision===observed;
  void options.read(current).catch(()=>{if(current())options.stale();}).finally(()=>{reading=false;run();});
 }
 function request(){if(disposed)return;pending=true;run();}
 return {request,foreground(active:boolean){
  if(disposed)return;
  if(foreground!==active){foreground=active;revision++;options.stale();}
  if(active)request();
  else pending=true;
 },dispose(){disposed=true;revision++;pending=false;}};
}
