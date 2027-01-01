const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export type AcademyPublicationScope={owner:string;course:string;version:string};
export type AcademyPublicationReceipt={identity_id:string;course_id:string;version_id:string;state:"DRAFT"|"PUBLISHED"|"RETIRED"};
export type AcademyPublicationRequest=(path:string,body:unknown|undefined,headers:Record<string,string>)=>Promise<unknown>;
export function academyPublicationPath(scope:AcademyPublicationScope){
 if(![scope.owner,scope.course,scope.version].every(value=>uuid.test(value)))throw Error("Некорректная версия курса.");
 return `/v1/academy/courses/${scope.course}/versions/${scope.version}/publish/confirmed-owner`;
}
export function requireAcademyPublication(value:unknown,scope:AcademyPublicationScope):AcademyPublicationReceipt{
 const receipt=value as AcademyPublicationReceipt;
 if(!receipt||receipt.identity_id!==scope.owner||receipt.course_id!==scope.course||receipt.version_id!==scope.version||!["DRAFT","PUBLISHED","RETIRED"].includes(receipt.state))throw Error("Точное состояние версии не подтверждено.");
 return receipt;
}
export async function readAcademyPublication(request:AcademyPublicationRequest,scope:AcademyPublicationScope){
 return requireAcademyPublication(await request(academyPublicationPath(scope),undefined,{"X-Academy-Identity":scope.owner}),scope);
}
// A mutation response alone is not proof. A failed or lost response still gets
// independent readback; no fallback to legacy publication and no automatic retry.
export async function confirmAcademyPublication(request:AcademyPublicationRequest,scope:AcademyPublicationScope){
 let failure:unknown;
 try{requireAcademyPublication(await request(academyPublicationPath(scope),{},{"X-Academy-Identity":scope.owner}),scope);}
 catch(error){failure=error;if([401,403].includes((error as {status?:number})?.status??0))throw error;}
 const receipt=await readAcademyPublication(request,scope);
 if(receipt.state==="PUBLISHED")return receipt;
 if(failure&&receipt.state==="DRAFT"&&[400,409,422].includes((failure as {status?:number})?.status??0))throw failure;
 return receipt;
}

export type AcademyOriginalRights={confirmed:boolean;provenance_ref?:string};
function academyOriginalRightsPath(scope:AcademyPublicationScope){
 if(![scope.owner,scope.course,scope.version].every(value=>uuid.test(value)))throw Error("Некорректная версия курса.");
 return `/v1/academy/courses/${scope.course}/versions/${scope.version}/rights/original`;
}
export async function readAcademyOriginalRights(request:AcademyPublicationRequest,scope:AcademyPublicationScope){
 const value=await request(academyOriginalRightsPath(scope),undefined,{"X-Academy-Identity":scope.owner}) as AcademyOriginalRights|null;
 if(!value||typeof value.confirmed!=="boolean"||(value.confirmed&&(typeof value.provenance_ref!=="string"||!value.provenance_ref.trim())))throw Error("Точное подтверждение прав не прочитано.");
 return value;
}
export async function confirmAcademyOriginalRights(request:AcademyPublicationRequest,scope:AcademyPublicationScope,source:string,current:()=>boolean):Promise<AcademyOriginalRights|null>{
 if(!source.trim())throw Error("Укажите источник материалов.");
 if(!current())return null;
 const before=await readAcademyOriginalRights(request,scope);
 if(!current())return null;
 if(before.confirmed)return before;
 try{await request(academyOriginalRightsPath(scope),{provenance_ref:source.trim(),acknowledged:true},{"X-Academy-Identity":scope.owner});}
 catch(error){const status=(error as {status?:number})?.status??0;if(status>=400&&status<500)throw error;}
 if(!current())return null;
 const after=await readAcademyOriginalRights(request,scope);
 if(!current())return null;
 if(!after.confirmed)throw Error("Права ещё не подтверждены. Проверьте сохранённое состояние этой версии.");
 return after;
}
