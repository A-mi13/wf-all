package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/pitches"
)

// Карточка поля, предложение правки и жалобы на фото (спека pitches §7.2, §3.4 п. 3, §3.5.2).

// GetPitchAdmin — GET /v1/pitches/{pitchId}.
func (h *Handler) GetPitchAdmin(ctx context.Context, req oapi.GetPitchAdminRequestObject) (oapi.GetPitchAdminResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.Pitch(ctx, st, req.PitchId, locale(req.Params.AcceptLanguage))
	if err != nil {
		return nil, err
	}
	return oapi.GetPitchAdmin200JSONResponse{Body: adminPitch(p),
		Headers: oapi.GetPitchAdmin200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// adminPitch — AdminPitch контракта (Task 9 отдаёт её же после решений).
func adminPitch(p pitches.AdminPitch) oapi.AdminPitch {
	out := oapi.AdminPitch{
		Id: p.ID, CityId: p.CityID, CityName: p.CityName, Name: p.Name, Address: p.Address,
		Location: oapi.PitchLocation{Lat: p.Location.Lat, Lon: p.Location.Lon},
		Surface:  oapi.PitchSurface(p.Surface), Kind: oapi.PitchKind(p.Kind), Formats: enums[oapi.MatchFormat](p.Formats),
		HasLighting: p.HasLighting, HasChangingRooms: p.HasChangingRooms, HasParking: p.HasParking,
		Bookable: p.Bookable, Free: p.Free, PricePerHourMinor: p.PricePerHourMinor, Currency: p.Currency,
		CityCurrency: p.CityCurrency, Note: p.Note,
		Status: oapi.PitchStatus(p.Status), MergedIntoId: p.MergedIntoID, Author: author(p.Author),
		Photos: make([]oapi.AdminPitchPhoto, 0, len(p.Photos)), PhotosAvailable: p.PhotosAvailable,
		Flags: enums[oapi.PitchQueueFlag](p.Flags), Similar: make([]oapi.AdminPitchSimilar, 0, len(p.Similar)),
		OpenProposals: make([]oapi.AdminPitchProposalRef, 0, len(p.OpenProposals)),
		Decision: oapi.AdminPitchDecision{ReviewedAt: p.Decision.ReviewedAt, ReviewedByLabel: p.Decision.ReviewedByLabel,
			RejectCode: enumPtr[oapi.PitchRejectionCode](p.Decision.RejectCode), RejectComment: p.Decision.RejectComment,
			ClosedAt: p.Decision.ClosedAt, CloseCode: enumPtr[oapi.PitchCloseCode](p.Decision.CloseCode)},
		CanMerge: p.CanMerge, Version: p.Version, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if p.District != nil {
		out.District = &oapi.PitchDistrict{Id: p.District.ID, Name: p.District.Name}
	}
	for _, ph := range p.Photos {
		out.Photos = append(out.Photos, oapi.AdminPitchPhoto{Id: ph.ID, Image: mediaImage(ph.Image),
			AddedBy: author(ph.AddedBy), CreatedAt: ph.CreatedAt, ReviewedAt: ph.ReviewedAt})
	}
	for _, s := range p.Similar {
		out.Similar = append(out.Similar, oapi.AdminPitchSimilar{Id: s.ID, Name: s.Name,
			Status: oapi.PitchStatus(s.Status), DistanceM: s.DistanceM})
	}
	for _, r := range p.OpenProposals {
		out.OpenProposals = append(out.OpenProposals, oapi.AdminPitchProposalRef{Id: r.ID, Author: author(r.Author),
			CreatedAt: r.CreatedAt})
	}
	return out
}

// GetPitchEditProposalAdmin — GET /v1/pitch-edit-proposals/{proposalId}.
func (h *Handler) GetPitchEditProposalAdmin(ctx context.Context, req oapi.GetPitchEditProposalAdminRequestObject) (oapi.GetPitchEditProposalAdminResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.Proposal(ctx, st, req.ProposalId)
	if err != nil {
		return nil, err
	}
	return oapi.GetPitchEditProposalAdmin200JSONResponse{Body: adminProposal(p),
		Headers: oapi.GetPitchEditProposalAdmin200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// adminProposal — AdminPitchEditProposal контракта (и ответ решений по предложению).
func adminProposal(p pitches.AdminProposal) oapi.AdminPitchEditProposal {
	body := oapi.AdminPitchEditProposal{Id: p.ID, PitchId: p.PitchID, PitchName: p.PitchName, CityId: p.CityID,
		CityCurrency: p.CityCurrency,
		PitchVersion: p.PitchVersion, Status: oapi.PitchEditStatus(p.Status), Author: author(p.Author),
		Rows: make([]oapi.PitchEditRow, 0, len(p.Rows)), CreatedAt: p.CreatedAt, DecidedAt: p.DecidedAt,
		RejectCode: enumPtr[oapi.PitchEditRejectionCode](p.RejectCode), Comment: p.Comment}
	for _, r := range p.Rows {
		body.Rows = append(body.Rows, oapi.PitchEditRow{Field: oapi.PitchField(r.Field), Current: r.Current,
			Proposed: r.Proposed})
	}
	return body
}

// ListPitchPhotoReports — GET /v1/pitches/{pitchId}/photos/{photoId}/reports.
func (h *Handler) ListPitchPhotoReports(ctx context.Context, req oapi.ListPitchPhotoReportsRequestObject) (oapi.ListPitchPhotoReportsResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	rs, err := h.svc.PhotoReports(ctx, st, req.PitchId, req.PhotoId)
	if err != nil {
		return nil, err
	}
	body := oapi.PitchPhotoReportList{Items: make([]oapi.PitchPhotoReport, 0, len(rs))}
	for _, r := range rs {
		body.Items = append(body.Items, oapi.PitchPhotoReport{ReasonCode: oapi.PitchPhotoReportReason(r.ReasonCode),
			Comment: r.Comment, CreatedAt: r.CreatedAt})
	}
	return oapi.ListPitchPhotoReports200JSONResponse{Body: body,
		Headers: oapi.ListPitchPhotoReports200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// enumPtr — строка домена в тип перечисления контракта (nil — null).
func enumPtr[T ~string](v *string) *T {
	if v == nil {
		return nil
	}
	out := T(*v)
	return &out
}
