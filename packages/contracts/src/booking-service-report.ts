import {parseClientPersonalView} from "./client-personal.ts";
export type ReportRole="CLIENT"|"SPECIALIST";
export type ReportKind="COMPLAINT"|"SAFETY_REPORT"|"TECHNICAL_FAILURE";
export type ReportState="RECEIVED"|"CONFIRMED"|"NOT_CONFIRMED";
export type BookingServiceReport={id:string;kind:ReportKind;state:ReportState;created_at:string;decided_at?:string};
export type BookingServiceReportView={reporter_role:ReportRole;identity_id:string;booking_id:string;technical_failure_eligible:boolean;reports:BookingServiceReport[]};
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export const reportKinds:ReportKind[]=["COMPLAINT","SAFETY_REPORT","TECHNICAL_FAILURE"];
export const reportKindLabel:Record<ReportKind,string>={COMPLAINT:"Жалоба на услугу",SAFETY_REPORT:"Проблема безопасности",TECHNICAL_FAILURE:"Разбор подтверждённого технического сбоя"};
export const reportStateLabel:Record<ReportState,string>={RECEIVED:"Зарегистрировано, решение ещё не принято",CONFIRMED:"Обращение рассмотрено: нарушение подтверждено",NOT_CONFIRMED:"Обращение рассмотрено: нарушение не подтверждено"};
export function reportReceiptLabel(report:BookingServiceReport){return report.kind==="TECHNICAL_FAILURE"?(report.state==="RECEIVED"?"Запрос разбора зарегистрирован. Решение ещё не принято.":report.state==="CONFIRMED"?"Запрос рассмотрен: технический сбой подтверждён независимой проверкой.":"Запрос рассмотрен: нарушение не подтверждено независимой проверкой."):reportStateLabel[report.state];}
export function bookingReportEligible(state:string){return ["CONFIRMED","COMPLETED","CANCELLED","NO_SHOW"].includes(state)}
export function bookingServiceReportPath(id:string,role:ReportRole="CLIENT"){if(!uuid.test(id))throw Error("BOOKING_REPORT_INVALID");return role==="SPECIALIST"?"/v1/specialist/bookings/"+id+"/technical-reports":"/v1/client/bookings/"+id+"/service-reports";}
const object=(value:unknown):Record<string,unknown>=>{if(!value||typeof value!=="object"||Array.isArray(value))throw Error("BOOKING_REPORT_INVALID");return value as Record<string,unknown>};
export function requireBookingServiceReport(value:unknown,kind?:ReportKind):BookingServiceReport{
 const r=object(value);
 if(typeof r.id!=="string"||!uuid.test(r.id)||!reportKinds.includes(r.kind as ReportKind)||(kind!==undefined&&r.kind!==kind)||!["RECEIVED","CONFIRMED","NOT_CONFIRMED"].includes(String(r.state))||typeof r.created_at!=="string"||!Number.isFinite(Date.parse(r.created_at))|| (r.state==="RECEIVED"?r.decided_at!==undefined:typeof r.decided_at!=="string"||!Number.isFinite(Date.parse(r.decided_at))||Date.parse(r.decided_at)<Date.parse(r.created_at)))throw Error("BOOKING_REPORT_INVALID");
 return {id:r.id,kind:r.kind as ReportKind,state:r.state as ReportState,created_at:r.created_at,...(typeof r.decided_at==="string"?{decided_at:r.decided_at}:{})};
}
export function requireBookingServiceReportView(value:unknown,id:string,identity?:string,role:ReportRole="CLIENT"):BookingServiceReportView{
 const r=object(value);if(!uuid.test(id)||r.booking_id!==id||r.reporter_role!==role||!Array.isArray(r.reports)||r.reports.length>3||typeof r.identity_id!=="string"||!uuid.test(r.identity_id)||(identity!==undefined&&r.identity_id!==identity)||typeof r.technical_failure_eligible!=="boolean")throw Error("BOOKING_REPORT_INVALID");
 const reports=r.reports.map(item=>requireBookingServiceReport(item));
 if((role==="SPECIALIST"&&reports.some(item=>item.kind!=="TECHNICAL_FAILURE"))||new Set(reports.map(item=>item.kind)).size!==reports.length||new Set(reports.map(item=>item.id)).size!==reports.length)throw Error("BOOKING_REPORT_INVALID");
 return {reporter_role:role,identity_id:r.identity_id as string,booking_id:id,technical_failure_eligible:r.technical_failure_eligible as boolean,reports};
}
// Canonical account then receipt; only one explicit POST, even on an unknown
// transport result. The expected owner is rechecked before and after readback.
type Request=(path:string,init?:RequestInit)=>Promise<{ok:boolean;status:number;value:unknown}>;
const check=(response:{ok:boolean;status:number})=>{if(!response.ok)throw Error(response.status===401||response.status===403?"BOOKING_REPORT_DENIED":"BOOKING_REPORT_UNAVAILABLE")};
async function owner(request:Request){const response=await request("/v1/client/personal");check(response);return parseClientPersonalView(response.value).identity_id;}
export const availableReportKinds=(view:BookingServiceReportView)=>reportKinds.filter(k=>(view.reporter_role==="CLIENT"||k==="TECHNICAL_FAILURE")&&(k!=="TECHNICAL_FAILURE"||view.technical_failure_eligible||view.reports.some(r=>r.kind===k)));
export async function readBookingReportJourney(id:string,kind:ReportKind|undefined,request:Request,expectedIdentity?:string,role:ReportRole="CLIENT"){
 const path=bookingServiceReportPath(id,role),identity=await owner(request);
 if(expectedIdentity!==undefined&&expectedIdentity!==identity)throw Error("BOOKING_REPORT_DENIED");
 const headers={"X-Booking-Report-Identity":identity};
 const read=async()=>{const response=await request(path,{headers});check(response);const view=requireBookingServiceReportView(response.value,id,identity,role);if(await owner(request)!==identity)throw Error("BOOKING_REPORT_DENIED");return view;};
 const before=await read();
 if(kind===undefined)return before;
 if(!availableReportKinds(before).includes(kind))throw Error("BOOKING_REPORT_DENIED");
 if(before.reports.some(r=>r.kind===kind))return before;
 let receipt:BookingServiceReport|undefined;
 try{
  const response=await request(role==="SPECIALIST"?"/v1/specialist/booking-technical-reports":"/v1/booking-service-reports",{method:"POST",headers:{...headers,"Content-Type":"application/json"},body:JSON.stringify({booking_id:id,kind})});
  if(response.status===401||response.status===403)throw Error("BOOKING_REPORT_DENIED");
  if(response.ok)receipt=requireBookingServiceReport(response.value,kind);
 }catch(cause){if(cause instanceof Error&&cause.message==="BOOKING_REPORT_DENIED")throw cause;}
 const result=await read();
 if(!result.reports.some(r=>r.kind===kind&&(!receipt||(r.id===receipt.id&&(receipt.state==="RECEIVED"||r.state===receipt.state)))))throw Error("BOOKING_REPORT_INVALID");
 return result;
}
