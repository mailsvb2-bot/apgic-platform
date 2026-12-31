const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const metrics=["enrollments","completed","active_access","pending_assessments","passed_assessments"] as const;
type Metrics=Record<typeof metrics[number],number>;
export type AcademyAuthorReport={identity_id?:string;totals?:Metrics&{course_count:number};next_cursor?:string;courses:(Metrics&{course_id:string;title:string})[];gross_captures:{course_id:string;currency:string;captured_count:number;captured_gross_minor:number;active_count:number;active_gross_minor:number}[];revenue_state:string};
export function academyAuthorReportPath(after=""){if(after&&!uuid.test(after))throw Error("Некорректная страница результатов");return "/v1/academy/author/report"+(after?"?after="+encodeURIComponent(after):"");}
export function requireAcademyAuthorReport(value:unknown,expected?:string,after=""):AcademyAuthorReport{
 const fail=()=>Error("Автор и результаты обучения не подтверждены");
 if(!value||typeof value!=="object")throw fail();
 const r=value as AcademyAuthorReport;
 if(!Array.isArray(r.courses)||r.courses.length>100||!Array.isArray(r.gross_captures)||typeof r.revenue_state!=="string")throw fail();
 // Initial legacy page can be shown, but never asserted as complete totals or used for continuation.
 if(r.identity_id===undefined){if(expected||after||r.next_cursor!==undefined||r.totals!==undefined)throw fail();return r;}
 if(!uuid.test(r.identity_id)||(expected&&expected!==r.identity_id)||!r.totals)throw fail();
 const nonnegative=(n:unknown)=>typeof n==="number"&&Number.isSafeInteger(n)&&n>=0;
 if(!nonnegative(r.totals.course_count)||r.totals.course_count<r.courses.length||!metrics.every(k=>nonnegative(r.totals![k])))throw fail();
 const seen=new Set<string>();
 for(const row of r.courses){if(!row||!uuid.test(row.course_id)||seen.has(row.course_id)||typeof row.title!=="string"||!metrics.every(k=>nonnegative(row[k])))throw fail();seen.add(row.course_id);}
 if(metrics.some(k=>r.courses.reduce((sum,c)=>sum+c[k],0)>r.totals![k]))throw fail();
 if(r.next_cursor!==undefined&&(r.courses.length!==100||r.next_cursor!==r.courses.at(-1)?.course_id||r.next_cursor===after))throw fail();
 return r;
}
