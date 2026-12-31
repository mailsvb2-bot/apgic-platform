import { NextRequest } from "next/server";
import {liveEventProxyOrigin,liveOrganizerProxyMutation,consultationPackageProxyMutation,specialistSlotProxyPatch,academyPurchaseEnrollmentProxyMutation,organizationWorkspaceProxyMutation,exactSlotHoldProxyMutation} from "../../../src/live-event-proxy-origin";

const origin = process.env.APGIC_API_ORIGIN ?? "http://127.0.0.1:43111";

async function proxy(
  request: NextRequest,
  context: { params: Promise<{ path: string[] }> },
) {
  const { path } = await context.params;
  const target = new URL(`/v1/${path.join("/")}`, origin);
  target.search = request.nextUrl.search;
  const headers = new Headers(request.headers);
  headers.delete("host");
  const hasBody = request.method !== "GET" && request.method !== "HEAD";
  const packageMutation=consultationPackageProxyMutation(request.method,path);
  const organizerMutation=liveOrganizerProxyMutation(request.method,path);
  const organizationMutation=organizationWorkspaceProxyMutation(request.method,path);
  const specialistSlotPatch=specialistSlotProxyPatch(request.method,path);
  const academyPurchaseMutation=academyPurchaseEnrollmentProxyMutation(request.method,path);
  const slotHoldMutation=exactSlotHoldProxyMutation(request.method,path);
  const captureObservation=request.method==="POST"&&path.length===5&&path[0]==="finance"&&path[1]==="operations"&&path[2]==="capture-attempts"&&path[4]==="observation";
  if(hasBody&&(path[0]==="live-events"||organizerMutation||organizationMutation||packageMutation||captureObservation||specialistSlotPatch||academyPurchaseMutation||slotHoldMutation)){
    try{
      // Origin-less native signed calls remain supported. An actual browser
      // mutation advertising Fetch Metadata must carry its same-origin Origin.
      if((organizerMutation||organizationMutation||packageMutation||captureObservation||specialistSlotPatch||academyPurchaseMutation||slotHoldMutation)&&headers.has("sec-fetch-site")&&!headers.get("origin"))throw new Error("PACKAGE_ORIGIN_REQUIRED");
      const normalized=liveEventProxyOrigin(headers.get("origin"),request.headers.get("host"),target);
      if(normalized!==null)headers.set("Origin",normalized);
    }catch{
      return Response.json({code:captureObservation?"AUTH_PERMISSION_DENIED":organizationMutation?"ORGANIZATION_SCOPE_DENIED":packageMutation?"CONSULTATION_PACKAGE_DENIED":specialistSlotPatch?"SPECIALIST_SCHEDULE_DENIED":slotHoldMutation?"DATA_SUBJECT_IDENTITY_MISMATCH":academyPurchaseMutation?"ACADEMY_ACCESS_DENIED":"LIVE_EVENT_FORBIDDEN",message_safe:"Недостаточно прав."},{status:403,headers:{"Cache-Control":"no-store"}});
    }
  }
  const response = await fetch(target, {
    method: request.method,
    headers,
    body: hasBody ? await request.arrayBuffer() : undefined,
    cache: "no-store",
    // Do not fetch OAuth provider HTML behind the APGIC origin.
    redirect: "manual",
  });
  const outgoing = new Headers(response.headers);
  outgoing.delete("content-encoding");
  outgoing.delete("content-length");
  return new Response(response.body, { status: response.status, headers: outgoing });
}

export const GET = proxy;
export const POST = proxy;
export const PUT = proxy;
export const DELETE = proxy;

// Do not widen unrelated PATCH routes through the public Next catch-all.
export async function PATCH(request:NextRequest,context:{params:Promise<{path:string[]}>}){
  const {path}=await context.params;
  if(!specialistSlotProxyPatch(request.method,path))return Response.json({code:"METHOD_NOT_ALLOWED",message_safe:"Метод недоступен."},{status:405,headers:{"Cache-Control":"no-store"}});
  return proxy(request,context);
}
