//go:build darwin

package desktop

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/hajimehoshi/ebiten/v2"
)

const nsModalResponseOK = int(1)

var (
	selOpenPanel                  = objc.RegisterName("openPanel")
	selSavePanel                  = objc.RegisterName("savePanel")
	selSetCanChooseFiles          = objc.RegisterName("setCanChooseFiles:")
	selSetCanChooseDirectories    = objc.RegisterName("setCanChooseDirectories:")
	selSetAllowsMultipleSelection = objc.RegisterName("setAllowsMultipleSelection:")
	selSetResolvesAliases         = objc.RegisterName("setResolvesAliases:")
	selSetShowsHiddenFiles        = objc.RegisterName("setShowsHiddenFiles:")
	selSetCanCreateDirectories    = objc.RegisterName("setCanCreateDirectories:")
	selSetTitle                   = objc.RegisterName("setTitle:")
	selSetNameFieldStringValue    = objc.RegisterName("setNameFieldStringValue:")
	selSetAllowedContentTypes     = objc.RegisterName("setAllowedContentTypes:")
	selSetAllowedFileTypes        = objc.RegisterName("setAllowedFileTypes:")
	selTypeWithFilenameExtension  = objc.RegisterName("typeWithFilenameExtension:")
	selRunModal                   = objc.RegisterName("runModal")
	selURL                        = objc.RegisterName("URL")
	selURLs                       = objc.RegisterName("URLs")
	selIsFileURL                  = objc.RegisterName("isFileURL")
	selIsFileReferenceURL         = objc.RegisterName("isFileReferenceURL")
	selFilePathURL                = objc.RegisterName("filePathURL")
	selFileSystemRepresentation   = objc.RegisterName("fileSystemRepresentation")
)

var loadDarwinUTTypeClass = sync.OnceValue(func() objc.Class {
	_, _ = purego.Dlopen("/System/Library/Frameworks/UniformTypeIdentifiers.framework/UniformTypeIdentifiers", purego.RTLD_LOCAL|purego.RTLD_NOW)
	return objc.GetClass("UTType")
})

func platformFileDialogs(ctx context.Context) fileDialogs {
	return newMacFileChooser(ctx, func(spec macFilePanelSpec) ([]string, nativeui.EffectStatus) {
		return runDarwinFilePanel(ctx, spec)
	}).dialogs()
}

func platformFileDropsAvailable() bool { return true }

func runDarwinFilePanel(ctx context.Context, spec macFilePanelSpec) ([]string, nativeui.EffectStatus) {
	if ctx != nil && ctx.Err() != nil {
		return nil, nativeui.EffectCancelled
	}
	var paths []string
	status := nativeui.EffectCancelled
	ebiten.RunOnMainThread(func() {
		pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(selNewAutoreleasePool)
		defer pool.Send(selDrainPool)
		if ctx != nil && ctx.Err() != nil {
			status = nativeui.EffectCancelled
			return
		}
		win := axFindWindow()
		if win == 0 || !objc.Send[bool](win, selIsVisible) {
			status = nativeui.EffectCancelled
			return
		}
		paths, status = presentDarwinFilePanelOnMainThread(spec)
	})
	return paths, status
}

func presentDarwinFilePanelOnMainThread(spec macFilePanelSpec) ([]string, nativeui.EffectStatus) {
	if spec.mode == macFileSave {
		return presentDarwinSavePanel(spec)
	}
	return presentDarwinOpenPanel(spec)
}

func presentDarwinOpenPanel(spec macFilePanelSpec) ([]string, nativeui.EffectStatus) {
	cls := objc.GetClass("NSOpenPanel")
	if cls == 0 {
		return nil, nativeui.EffectFailed
	}
	panel := objc.ID(cls).Send(selOpenPanel)
	if panel == 0 {
		return nil, nativeui.EffectFailed
	}
	panel.Send(selSetCanChooseFiles, spec.mode != macFileOpenFolder)
	panel.Send(selSetCanChooseDirectories, spec.mode == macFileOpenFolder)
	panel.Send(selSetAllowsMultipleSelection, spec.mode == macFileOpenMultiple)
	panel.Send(selSetResolvesAliases, false)
	panel.Send(selSetShowsHiddenFiles, false)
	if spec.title != "" {
		panel.Send(selSetTitle, axString(spec.title))
	}
	applyDarwinPanelExtensions(panel, spec.extensions)
	if objc.Send[int](panel, selRunModal) != nsModalResponseOK {
		return nil, nativeui.EffectCancelled
	}
	if spec.mode == macFileOpenMultiple {
		return darwinPanelURLs(panel.Send(selURLs))
	}
	path, ok := darwinFileURLPath(panel.Send(selURL))
	if !ok {
		return nil, nativeui.EffectFailed
	}
	return []string{path}, nativeui.EffectCompleted
}

func presentDarwinSavePanel(spec macFilePanelSpec) ([]string, nativeui.EffectStatus) {
	cls := objc.GetClass("NSSavePanel")
	if cls == 0 {
		return nil, nativeui.EffectFailed
	}
	panel := objc.ID(cls).Send(selSavePanel)
	if panel == 0 {
		return nil, nativeui.EffectFailed
	}
	panel.Send(selSetCanCreateDirectories, true)
	panel.Send(selSetShowsHiddenFiles, false)
	if spec.title != "" {
		panel.Send(selSetTitle, axString(spec.title))
	}
	if spec.defaultName != "" {
		panel.Send(selSetNameFieldStringValue, axString(spec.defaultName))
	}
	applyDarwinPanelExtensions(panel, spec.extensions)
	if objc.Send[int](panel, selRunModal) != nsModalResponseOK {
		return nil, nativeui.EffectCancelled
	}
	path, ok := darwinFileURLPath(panel.Send(selURL))
	if !ok {
		return nil, nativeui.EffectFailed
	}
	return []string{path}, nativeui.EffectCompleted
}

func applyDarwinPanelExtensions(panel objc.ID, extensions []string) {
	if panel == 0 || len(extensions) == 0 {
		return
	}
	if objc.Send[bool](panel, selRespondsToSelector, selSetAllowedContentTypes) {
		if utClass := loadDarwinUTTypeClass(); utClass != 0 {
			types := make([]objc.ID, 0, len(extensions))
			for _, ext := range extensions {
				if ut := objc.ID(utClass).Send(selTypeWithFilenameExtension, axString(ext)); ut != 0 {
					types = append(types, ut)
				}
			}
			if len(types) > 0 {
				panel.Send(selSetAllowedContentTypes, axArray(types))
				return
			}
		}
	}
	if objc.Send[bool](panel, selRespondsToSelector, selSetAllowedFileTypes) {
		ids := make([]objc.ID, 0, len(extensions))
		for _, ext := range extensions {
			ids = append(ids, axString(ext))
		}
		panel.Send(selSetAllowedFileTypes, axArray(ids))
	}
}

func darwinPanelURLs(array objc.ID) ([]string, nativeui.EffectStatus) {
	if array == 0 {
		return nil, nativeui.EffectFailed
	}
	count := int(objc.Send[uint](array, selCount))
	if count <= 0 {
		return nil, nativeui.EffectFailed
	}
	paths := make([]string, 0, count)
	for i := range count {
		path, ok := darwinFileURLPath(array.Send(selObjectAtIndex, uint(i)))
		if !ok {
			return nil, nativeui.EffectFailed
		}
		paths = append(paths, path)
	}
	return paths, nativeui.EffectCompleted
}

func darwinFileURLPath(url objc.ID) (string, bool) {
	if url == 0 || !objc.Send[bool](url, selIsFileURL) {
		return "", false
	}
	if objc.Send[bool](url, selIsFileReferenceURL) {
		url = url.Send(selFilePathURL)
		if url == 0 {
			return "", false
		}
	}
	path := objc.Send[string](url, selFileSystemRepresentation)
	if !isValidMacSelectedPath(path) {
		return "", false
	}
	return path, true
}
