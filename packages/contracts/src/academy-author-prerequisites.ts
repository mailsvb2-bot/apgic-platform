const uuid=(x:unknown):x is string=>typeof x==="string"&&/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(x);
export type AcademyVersionPrerequisite={course_id:string;version_id:string;title:string;version_no:number};
export type PrerequisiteScope={owner:string;course:string;version:string};
export type AuthorPrerequisitePage={identity_id:string;course_id:string;version_id:string;state:string;revision:string;required:AcademyVersionPrerequisite[];options:AcademyVersionPrerequisite[];next_cursor?:string};
export type PrerequisiteChange={expected_revision:string;prerequisite_version_id:string;action:"ADD"|"REMOVE"};
export type PrerequisiteRequest=(path:string,body:PrerequisiteChange|undefined,owner:string)=>Promise<unknown>;
export type PrerequisiteIntent={command:PrerequisiteChange;expected:string[]};
export function requirePrerequisiteItems(value:unknown,target:string):AcademyVersionPrerequisite[]{
 if(!Array.isArray(value))throw Error("Предварительные курсы не подтверждены.");
 let previous="";
 for(const item of value){if(!item||!uuid(item.course_id)||!uuid(item.version_id)||item.version_id===target||typeof item.title!=="string"||!item.title.trim()||!Number.isSafeInteger(item.version_no)||item.version_no<1||item.version_id<=previous)throw Error("Предварительные курсы не подтверждены.");previous=item.version_id;}
 return value;
}
export function requireAuthorPrerequisites(value:unknown,scope:PrerequisiteScope):AuthorPrerequisitePage{
 const p=value as AuthorPrerequisitePage|null;
 if(!p||!uuid(scope.owner)||!uuid(scope.course)||!uuid(scope.version)||p.identity_id!==scope.owner||p.course_id!==scope.course||p.version_id!==scope.version)throw Object.assign(Error("Полномочие автора не подтверждено."),{status:403});
 if(!["DRAFT","PUBLISHED","RETIRED"].includes(p.state)||!/^[a-f0-9]{64}$/.test(p.revision))throw Error("Версия правил не подтверждена.");
 requirePrerequisiteItems(p.required,scope.version);requirePrerequisiteItems(p.options,scope.version);
 if(p.options.length>50||p.options.some(x=>x.course_id===scope.course)||p.state!=="DRAFT"&&p.options.length||p.next_cursor!==undefined&&(!uuid(p.next_cursor)||p.options.length!==50||p.options.at(-1)?.version_id!==p.next_cursor))throw Error("Список доступных предварительных курсов не подтверждён.");
 return p;
}
export function prerequisitePath(scope:PrerequisiteScope,after=""){
 if(!uuid(scope.owner)||!uuid(scope.course)||!uuid(scope.version)||after&&!uuid(after))throw Error("Некорректная версия курса.");
 return "/v1/academy/versions/"+scope.version+"/prerequisites/confirmed-owner"+(after?"?after="+after:"");
}
export async function readAuthorPrerequisites(scope:PrerequisiteScope,request:PrerequisiteRequest,after=""){
 return requireAuthorPrerequisites(await request(prerequisitePath(scope,after),undefined,scope.owner),scope);
}
export function prerequisiteIntent(page:AuthorPrerequisitePage,version:string,action:"ADD"|"REMOVE"):PrerequisiteIntent{
 const expected=page.required.map(x=>x.version_id);
 if(page.state!=="DRAFT"||!uuid(version)||action==="ADD"&&(expected.includes(version)||!page.options.some(x=>x.version_id===version))||action==="REMOVE"&&!expected.includes(version))throw Error("Выберите действующее правило черновика.");
 return {command:{expected_revision:page.revision,prerequisite_version_id:version,action},expected:(action==="ADD"?[...expected,version]:expected.filter(x=>x!==version)).sort()};
}
export async function confirmAuthorPrerequisite(scope:PrerequisiteScope,intent:PrerequisiteIntent,request:PrerequisiteRequest,current:()=>boolean,readOnly=false){
 if(!current())return null;
 const matches=(p:AuthorPrerequisitePage)=>p.state==="DRAFT"&&JSON.stringify(p.required.map(x=>x.version_id))===JSON.stringify(intent.expected);
 if(!readOnly){try{const p=requireAuthorPrerequisites(await request(prerequisitePath(scope),intent.command,scope.owner),scope);if(!current())return null;if(!matches(p))throw Error("Ответ изменения не подтверждён.")}
 catch(error){if(!current())return null;const code=(error as {status?:number})?.status;if(code!==undefined&&code>=400&&code<500&&code!==408)throw error;}}
 const p=await readAuthorPrerequisites(scope,request);if(!current())return null;
 return {page:p,confirmed:matches(p)};
}
export function prerequisiteLabel(row:AcademyVersionPrerequisite){return row.title+" · версия "+row.version_no}
