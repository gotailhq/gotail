// The dialogs in which a rich text gets a link or an image.

import { useContext, useState } from "react";
import { Description, FieldError, Input, Label, TextField, ToggleButton, ToggleButtonGroup } from "@heroui/react";
import { ApiError, uploadMedia } from "../api";
import { PERM, useCan } from "../auth";
import { extras, type RichTextContext } from "../extensions";
import { SVG, titleFromFile } from "../format";
import { reasonOf } from "../hooks";
import { answerApi, fetchApiQuery, invalidateApi } from "../query";
import { complete, REFERENCE, wrongWith } from "../tiptap/address";
import { toast } from "../toast";
import { ChooseModal } from "./chooser-modal";
import { documentItemPath, mediaItemPath, pageItemPath } from "./chooserdata";
import { EditedPage, pagesToChoose } from "./page-chooser";
import { useMediaToChoose } from "./media-chooser";

const itemPath = { page: pageItemPath, document: documentItemPath, image: mediaItemPath };

export const lookUp: RichTextContext["lookUp"] = async (address) => {
  const [, kind, id] = REFERENCE.exec(address) ?? [];
  if (!kind) return { title: address, url: address };
  try {
    const answer = await fetchApiQuery<any>(itemPath[kind as keyof typeof itemPath](Number(id)));
    const [found] = answer.rows ?? answer.documents ?? answer.images;
    if (!found) return null;
    return { title: found.title, url: found.link ?? found.url ?? found.file_url, alt: found.alt_text, width: found.mime === SVG ? found.width : undefined };
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return null;
    return { title: `${kind} #${id}`, url: "" }; // the account may not see it, or the server does not answer
  }
};

export const uploadImage: RichTextContext["uploadImage"] = async (file) => {
  try {
    if (!extras.hasPerm(PERM.mediaUpload)) throw new ApiError(403, "Your group may not upload images.");
    const { image } = await uploadMedia(file, titleFromFile("", file, null));
    void invalidateApi("/media");
    answerApi(mediaItemPath(image.id), { images: [image] }); // so that lookUp knows it when the editor asks
    return { src: `image:${image.id}`, title: image.title };
  } catch (err) {
    toast("err", `${file.name} was not uploaded`, { description: reasonOf(err, "The upload did not get through.") });
    return null;
  }
};

type Asked<T> = { now?: string; onClose: (chosen: T | null) => void };

export function LinkDialog({ now = "", onClose }: Asked<{ href: string; title: string }>) {
  const can = useCan();
  const kinds = { ...(can(PERM.pageView) && { page: "Page" }), ...(can(PERM.mediaView) && { document: "Document" }), address: "Address" };
  const [, was = now && "address", id] = REFERENCE.exec(now) ?? [];
  const [kind, setKind] = useState(was in kinds ? was : Object.keys(kinds)[0]);
  const [address, setAddress] = useState(was === "address" ? now : "");
  const [wrong, setWrong] = useState("");
  const documents = useMediaToChoose("document");
  const label = now ? "Change link" : "Insert link";
  return (
    <ChooseModal
      open
      onOpenChange={() => onClose(null)}
      heading={label}
      actionLabel={label}
      initialId={was === kind ? Number(id) : 0}
      start={useContext(EditedPage).above}
      toolbar={
        <ToggleButtonGroup aria-label="Link to" size="sm" selectionMode="single" disallowEmptySelection selectedKeys={[kind]} onSelectionChange={([next]) => setKind(String(next))}>
          {Object.entries(kinds).map(([key, name]) => (
            <ToggleButton key={key} id={key}>
              {name}
            </ToggleButton>
          ))}
        </ToggleButtonGroup>
      }
      {...(kind === "document" ? documents : pagesToChoose({}))}
      form={
        kind === "address"
          ? {
              label,
              render: (formId) => (
                <form
                  id={formId}
                  onSubmit={(e) => {
                    e.preventDefault();
                    e.stopPropagation(); // or React also submits the form that the text is in
                    const href = complete(address);
                    const why = wrongWith(href);
                    if (why) setWrong(why);
                    else if (href) onClose({ href, title: address.trim() });
                  }}
                >
                  <TextField
                    value={address}
                    onChange={(typed) => {
                      setAddress(typed);
                      setWrong("");
                    }}
                    isInvalid={!!wrong}
                    autoFocus
                    fullWidth
                  >
                    <Label>Address</Label>
                    <Input placeholder="example.com/tickets" />
                    {wrong ? <FieldError>{wrong}</FieldError> : <Description>A web address, an email address, or a part of this page such as #prices.</Description>}
                  </TextField>
                </form>
              ),
            }
          : undefined
      }
      onPick={async (id) => {
        const href = `${kind}:${id}`;
        onClose({ href, title: (await lookUp(href))?.title ?? "" });
        return false; // closed already
      }}
    />
  );
}

export function ImageDialog({ now = "", onClose }: Asked<{ src: string; title: string }>) {
  return (
    <ChooseModal
      open
      onOpenChange={() => onClose(null)}
      heading={now ? "Change image" : "Insert image"}
      actionLabel={now ? "Change image" : "Insert image"}
      initialId={Number(REFERENCE.exec(now)?.[2] ?? 0)}
      {...useMediaToChoose("image")}
      onPick={async (id) => {
        const src = `image:${id}`;
        onClose({ src, title: (await lookUp(src))?.title ?? "" });
        return false;
      }}
    />
  );
}
