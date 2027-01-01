const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export type AuthorCourseIdentity={id:string;version_id:string;author_id?:string};
export type AuthorCoursePage<T>={identity_id?:string;courses:T[];next_cursor?:string};

export function academyAuthorCoursePagePath(after="",selected=""){
 if((after&&!uuid.test(after))||(selected&&!uuid.test(selected))||(after&&selected))throw Error("Некорректная страница авторских курсов.");
 return "/v1/academy/my-courses"+(after?"?after="+encodeURIComponent(after):selected?"?selected="+encodeURIComponent(selected):"");
}
export function requireAcademyAuthorCoursePage<T extends AuthorCourseIdentity>(value:unknown,expected?:string,selected?:string):AuthorCoursePage<T>{
 const fail=()=>Object.assign(Error("Владелец и версия авторского курса не подтверждены."),{status:403});
 if(!value||typeof value!=="object")throw fail();
 const page=value as AuthorCoursePage<T>;
 if(!Array.isArray(page.courses)||page.courses.length>100)throw fail();
 // Compatibility with a preceding server release: only its existing initial
 // list may be shown. It never authorizes continuation or exact readback.
 if(page.identity_id===undefined){
  if(expected||selected||page.next_cursor!==undefined)throw fail();
  return page;
 }
 if(!uuid.test(page.identity_id)||(expected&&page.identity_id!==expected))throw fail();
 const seen=new Set<string>();
 for(const c of page.courses){
  if(!c||typeof c.id!=="string"||!uuid.test(c.id)||seen.has(c.id)||c.author_id!==page.identity_id||
     typeof c.version_id!=="string"||(c.version_id!==""&&!uuid.test(c.version_id)))throw fail();
  seen.add(c.id);
 }
 if(selected&&(page.next_cursor!==undefined||page.courses.length!==1||page.courses[0].id!==selected))throw fail();
 if(page.next_cursor!==undefined&&(page.courses.length!==100||page.next_cursor!==page.courses.at(-1)?.id))throw fail();
 return page;
}

// A draft version is a derivative of one exact published version, not a new
// course. The signed author projection remains the read-after-write owner.
export type AcademyVersionSource=AuthorCourseIdentity&{product_id:string;version_no:number;state:string};
export type AcademyVersionIntent={owner:string;course:string;product:string;source:string;sourceNo:number;ackVersion?:string};
export function academyVersionIntent(owner:string,source:AcademyVersionSource):AcademyVersionIntent {
 if(![owner,source.id,source.product_id,source.version_id].every(value=>uuid.test(value))||source.author_id!==owner||source.state!=="PUBLISHED"||!Number.isSafeInteger(source.version_no)||source.version_no<1)throw Error("Подтвердите текущую опубликованную версию курса.");
 return {owner,course:source.id,product:source.product_id,source:source.version_id,sourceNo:source.version_no};
}
export function academyVersionSourceStillCurrent(value:AcademyVersionSource,intent:AcademyVersionIntent):boolean {
 return value.id===intent.course&&value.product_id===intent.product&&value.author_id===intent.owner&&value.version_id===intent.source&&value.version_no===intent.sourceNo&&value.state==="PUBLISHED";
}
export function academyVersionAcknowledgement(value:unknown,intent:AcademyVersionIntent):string|undefined {
 const draft=value as AcademyVersionSource|null;
 if(draft?.id===intent.course&&typeof draft.version_id==="string"&&uuid.test(draft.version_id)&&draft.version_id!==intent.source&&draft.version_no===intent.sourceNo+1&&draft.state==="DRAFT")return draft.version_id;
}
export function academyVersionDraftMatches(value:AcademyVersionSource,intent:AcademyVersionIntent):boolean {
 return value.product_id===intent.product&&value.author_id===intent.owner&&Boolean(academyVersionAcknowledgement(value,intent))&&(!intent.ackVersion||value.version_id===intent.ackVersion);
}
