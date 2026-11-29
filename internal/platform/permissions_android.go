//go:build android

package platform

/*
#include <jni.h>
#include <stdlib.h>

static int check_and_request_permission(JNIEnv *env, jobject activity, const char *perm) {
	if (!env || !activity || !perm) {
		return 1;
	}
	jclass actClass = (*env)->GetObjectClass(env, activity);
	if (!actClass) return 1;

	jmethodID checkSelf = (*env)->GetMethodID(env, actClass, "checkSelfPermission", "(Ljava/lang/String;)I");
	if (!checkSelf) {
		(*env)->ExceptionClear(env);
		return 1; // API < 23: granted at install time
	}
	jstring jPerm = (*env)->NewStringUTF(env, perm);
	jint granted = (*env)->CallIntMethod(env, activity, checkSelf, jPerm);
	if ((*env)->ExceptionCheck(env)) {
		(*env)->ExceptionClear(env);
		(*env)->DeleteLocalRef(env, jPerm);
		return 1;
	}
	if (granted == 0) { // PackageManager.PERMISSION_GRANTED
		(*env)->DeleteLocalRef(env, jPerm);
		return 1;
	}

	jmethodID reqPerm = (*env)->GetMethodID(env, actClass, "requestPermissions", "([Ljava/lang/String;I)V");
	if (reqPerm) {
		jclass strClass = (*env)->FindClass(env, "java/lang/String");
		jobjectArray arr = (*env)->NewObjectArray(env, 1, strClass, jPerm);
		(*env)->CallVoidMethod(env, activity, reqPerm, arr, (jint)1001);
		if ((*env)->ExceptionCheck(env)) {
			(*env)->ExceptionClear(env);
		}
		(*env)->DeleteLocalRef(env, arr);
	}
	(*env)->DeleteLocalRef(env, jPerm);
	return 0;
}
*/
import "C"

import (
	"unsafe"

	"fyne.io/fyne/v2/driver"
)

func ensureAndroidPermission(permission string) bool {
	granted := true
	driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok || ac == nil || ac.Env == 0 || ac.Ctx == 0 {
			return nil
		}
		cPerm := C.CString(permission)
		defer C.free(unsafe.Pointer(cPerm))
		res := C.check_and_request_permission(
			(*C.JNIEnv)(unsafe.Pointer(ac.Env)),
			(C.jobject)(unsafe.Pointer(ac.Ctx)),
			cPerm,
		)
		granted = (res != 0)
		return nil
	})
	return granted
}

// EnsureAudioPermission checks and requests android.permission.RECORD_AUDIO on Android API 23+.
func EnsureAudioPermission() bool {
	return ensureAndroidPermission("android.permission.RECORD_AUDIO")
}

// EnsureCameraPermission checks and requests android.permission.CAMERA on Android API 23+.
func EnsureCameraPermission() bool {
	return ensureAndroidPermission("android.permission.CAMERA")
}
