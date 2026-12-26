import {LiveEventCalendarExport} from "../../../../src/booking-calendar-export";
export default async function Page({params}:{params:Promise<{id:string}>}){
 const {id}=await params;return <LiveEventCalendarExport eventID={id}/>;
}
