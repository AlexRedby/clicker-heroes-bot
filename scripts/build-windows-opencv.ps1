param(
    [Parameter(Mandatory)]
    [string] $BuildRoot
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$winlibs = Join-Path $BuildRoot 'winlibs'
$compilerBin = Join-Path $winlibs 'mingw64/bin'
$gcc = Join-Path $compilerBin 'gcc.exe'
$gxx = Join-Path $compilerBin 'g++.exe'
if (!(Test-Path $gcc) -or !(Test-Path $gxx)) {
    $release = '15.2.0posix-14.0.0-ucrt-r7'
    $asset = 'winlibs-x86_64-posix-seh-gcc-15.2.0-mingw-w64ucrt-14.0.0-r7.7z'
    $archive = Join-Path $BuildRoot $asset
    $sha256 = 'a914feafd7462126637d4b8196a31f3fb856ad929768ceb092c99969b43675b3'
    Invoke-WebRequest "https://github.com/brechtsanders/winlibs_mingw/releases/download/$release/$asset" -OutFile $archive
    if ((Get-FileHash $archive -Algorithm SHA256).Hash -ne $sha256) {
        throw 'WinLibs archive checksum mismatch'
    }
    7z x $archive "-o$winlibs" -y -bso0
}

$env:PATH = "$compilerBin;$env:PATH"
& $gcc --version

# GoCV 0.43.0 uses these OpenCV modules, including ArUco through objdetect.
$modules = 'core,imgproc,imgcodecs,features2d,calib3d,dnn,highgui,objdetect,photo,video,videoio,flann'
$install = (Join-Path $BuildRoot 'opencv-install').Replace('\', '/')
if (!(Test-Path "$install/lib/libopencv_core4130.dll.a")) {
    $revision = 'fe38fc608f6acb8b68953438a62305d8318f4fcd' # OpenCV 4.13.0
    $sourceArchive = Join-Path $BuildRoot 'opencv.tar.gz'
    Invoke-WebRequest "https://codeload.github.com/opencv/opencv/tar.gz/$revision" -OutFile $sourceArchive
    tar -xzf $sourceArchive -C $BuildRoot

    $source = Join-Path $BuildRoot "opencv-$revision"
    $build = Join-Path $BuildRoot 'opencv-build'
    cmake -S $source -B $build -G Ninja `
        "-DCMAKE_C_COMPILER=$gcc" "-DCMAKE_CXX_COMPILER=$gxx" `
        -DCMAKE_BUILD_TYPE=Release "-DCMAKE_INSTALL_PREFIX=$install" `
        -DOPENCV_BIN_INSTALL_PATH=bin -DOPENCV_LIB_INSTALL_PATH=lib `
        "-DBUILD_LIST=$modules" -DBUILD_SHARED_LIBS=ON `
        -DBUILD_TESTS=OFF -DBUILD_PERF_TESTS=OFF -DBUILD_EXAMPLES=OFF -DBUILD_opencv_apps=OFF `
        -DENABLE_PRECOMPILED_HEADERS=OFF -DCPU_DISPATCH= `
        -DWITH_IPP=OFF -DWITH_MSMF=OFF -DWITH_FFMPEG=OFF -DWITH_GSTREAMER=OFF `
        -DWITH_OPENCL_D3D11_NV=OFF -DOPENCV_ALLOCATOR_STATS_COUNTER_TYPE=int64_t
    cmake --build $build --target install --parallel ([Environment]::ProcessorCount)
}

$libraries = ($modules.Split(',') | ForEach-Object { "-lopencv_${_}4130" }) -join ' '
@(
    'CC=gcc.exe'
    'CXX=g++.exe'
    'CGO_CXXFLAGS=--std=c++11 -DNDEBUG'
    "CGO_CPPFLAGS=`"-I$install/include`""
    "CGO_LDFLAGS=`"-L$install/lib`" $libraries"
) | Add-Content -Encoding utf8 -Path $env:GITHUB_ENV
@($compilerBin, "$install/bin") | Add-Content -Encoding utf8 -Path $env:GITHUB_PATH
