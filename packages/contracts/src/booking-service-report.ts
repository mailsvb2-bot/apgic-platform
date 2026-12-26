export type ReportKind="COMPLAINT"|"SAFETY_REPORT";
export type ReportState="RECEIVED"|"CONFIRMED"|"NOT_CONFIRMED";
export type BookingServiceReport={id:string;kind:ReportKind;state:ReportState;created_at:string;decided_at?:string};
export type BookingServiceReportView={booking_id:string;reports:BookingServiceReport[]};
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export const reportKinds:ReportKind[]=["COMPLAINT","SAFETY_REPORT"];
export const reportKindLabel:Record<ReportKind,string>={COMPLAINT:"Жалоба на услугу",SAFETY_REPORT:"Проблема безопасности"};
export const reportStateLabel:Record<ReportState,string>={RECEIVED:"Зарегистрировано, решение ещё не принято",CONFIRMED:"Обращение рассмотрено: нарушение подтверждено",NOT_CONFIRMED:"Обращение рассмотрено: нарушение не подтверждено"};
export function bookingReportEligible(state:string){return ["CONFIRMED","COMPLETED","CANCELLED","NO_SHOW"].includes(state)}
export function bookingServiceReportPath(id:string){if(!uuid.test(id))throw Error("BOOKING_REPORT_INVALID");return "/v1/client/bookings/"+id+"/service-reports";}
const object=(value:unknown):Record<string,unknown>=>{if(!value||typeof value!=="object"||Array.isArray(value))throw Error("BOOKING_REPORT_INVALID");return value as Record<string,unknown>};
export function requireBookingServiceReport(value:unknown,kind?:ReportKind):BookingServiceReport{
 const r=object(value);
 if(typeof r.id!=="string"||!uuid.test(r.id)||!reportKinds.includes(r.kind as ReportKind)||(kind!==undefined&&r.kind!==kind)||!["RECEIVED","CONFIRMED","NOT_CONFIRMED"].includes(String(r.state))||typeof r.created_at!=="string"||!Number.isFinite(Date.parse(r.created_at))|| (r.state==="RECEIVED"?r.decided_at!==undefined:typeof r.decided_at!=="string"||!Number.isFinite(Date.parse(r.decided_at))||Date.parse(r.decided_at)<Date.parse(r.created_at)))throw Error("BOOKING_REPORT_INVALID");
 return {id:r.id,kind:r.kind as ReportKind,state:r.state as ReportState,created_at:r.created_at,...(typeof r.decided_at==="string"?{decided_at:r.decided_at}:{})};
}
export function requireBookingServiceReportView(value:unknown,id:string):BookingServiceReportView{
 const r=object(value);if(!uuid.test(id)||r.booking_id!==id||!Array.isArray(r.reports)||r.reports.length>2)throw Error("BOOKING_REPORT_INVALID");
 const reports=r.reports.map(item=>requireBookingServiceReport(item));
 if(new Set(reports.map(item=>item.kind)).size!==reports.length||new Set(reports.map(item=>item.id)).size!==reports.length)throw Error("BOOKING_REPORT_INVALID");
 return {booking_id:id,reports};
}
// Both clients use this exact POST then independent GET. Unknown transport
// result is retryable; never display a receipt until durable readback matches.
export async function readBookingReportJourney(id:string,kind:ReportKind|undefined,request:(path:string,init?:RequestInit)=>Promise<{ok:boolean;status:number;value:unknown}>){
 let receipt:BookingServiceReport|undefined;
 if(kind!==undefined){
  if(!reportKinds.includes(kind))throw Error("BOOKING_REPORT_INVALID");
  const response=await request("/v1/booking-service-reports",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({booking_id:id,kind})});
  if(!response.ok)throw Error(response.status===401||response.status===403?"BOOKING_REPORT_DENIED":"BOOKING_REPORT_UNAVAILABLE");
  receipt=requireBookingServiceReport(response.value,kind);
 }
 const response=await request(bookingServiceReportPath(id));
 if(!response.ok)throw Error(response.status===401||response.status===403?"BOOKING_REPORT_DENIED":"BOOKING_REPORT_UNAVAILABLE");
 const result=requireBookingServiceReportView(response.value,id);
 if(receipt&&!result.reports.some(r=>r.id===receipt!.id&&r.kind===receipt!.kind&&(receipt!.state==="RECEIVED"||r.state===receipt!.state)))throw Error("BOOKING_REPORT_INVALID");
 return result;
}
