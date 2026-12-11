package modloader

import (
	"net/http"

	"github.com/SamuelChung2010/MineGo/core/netx"
)

func quiltMeta(client *http.Client, mirror netx.Mirror) loaderMeta {
	return loaderMeta{client, mirror, "https://meta.quiltmc.org/v3/versions/loader", Quilt}
}
